// Package cdp connects to the local Claude Desktop main-process debugger.
package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	dialTimeout = 4 * time.Second
	evalTimeout = 20 * time.Second
)

// ErrUnavailable means no complete evaluation request was sent to the debugger.
var ErrUnavailable = errors.New("CDP_UNAVAILABLE")

// ErrNoReply means a complete request was sent and its outcome is unknown.
var ErrNoReply = errors.New("CDP_NO_REPLY")

// EvalError holds the debugger's exception details from a failed JavaScript evaluation.
type EvalError struct {
	Details json.RawMessage
}

func (e *EvalError) Error() string {
	return "CDP evaluation failed: " + string(e.Details)
}

// Conn is a debugger client. It reconnects on the next call after a disconnect.
type Conn struct {
	port int

	mu      sync.Mutex
	current *session
	closed  bool
	dialing chan struct{}
}

// Target pins a set of evaluations to one debugger WebSocket and renderer generation.
type Target struct {
	session *session
	done    chan struct{}
}

// Target returns the current WebSocket, reconnecting if necessary before pinning it.
func (c *Conn) Target(ctx context.Context) (*Target, error) {
	s, err := c.getSession(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return nil, unavailable("connection closed", s.err)
	default:
	}
	if s.target == nil {
		s.target = &Target{session: s, done: make(chan struct{})}
	}
	return s.target, nil
}

// Done closes when the pinned connection is lost or invalidated.
func (t *Target) Done() <-chan struct{} {
	return t.done
}

// ConnectionDone identifies the debugger WebSocket across renderer selections.
// It closes when that WebSocket is lost.
func (t *Target) ConnectionDone() <-chan struct{} {
	return t.session.done
}

// Evaluate sends an expression on the pinned WebSocket. A missing renderer
// invalidates the target so callers reselect and recheck the window.
func (t *Target) Evaluate(ctx context.Context, expr string) (json.RawMessage, error) {
	return t.EvaluateWithTimeout(ctx, expr, evalTimeout)
}

// EvaluateWithTimeout allows a registered write to use its own reply budget.
func (t *Target) EvaluateWithTimeout(ctx context.Context, expr string, timeout time.Duration) (json.RawMessage, error) {
	return t.evaluate(ctx, expr, timeout)
}

// EvaluateRead evaluates a read whose missing reply can be discarded without
// waiting for unrelated calls on the same connection.
func (t *Target) EvaluateRead(ctx context.Context, expr string) (json.RawMessage, error) {
	return t.evaluate(ctx, expr, evalTimeout)
}

func (t *Target) evaluate(ctx context.Context, expr string, timeout time.Duration) (json.RawMessage, error) {
	if err := t.check(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := t.session.evaluate(ctx, expr)
	if id, _ := pageExpressionID(expr); id != 0 && isMissingWindow(err) {
		t.session.invalidateTarget(t)
		return nil, unavailable("chat window closed", err)
	}
	return result, err
}

func (t *Target) check() error {
	select {
	case <-t.session.done:
		return unavailable("connection closed", t.session.err)
	case <-t.done:
		return unavailable("chat window closed", nil)
	default:
		return nil
	}
}

type session struct {
	socket *webSocket
	done   chan struct{}
	once   sync.Once
	err    error // Published by closing done.

	mu      sync.Mutex
	target  *Target
	nextID  uint64
	pending map[uint64]chan protocolReply

	chatGate chan struct{}
	chatID   atomic.Int64 // Changes are serialized by chatGate.
}

type protocolReply struct {
	ID     uint64       `json:"id"`
	Result runtimeReply `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Dial discovers the first Node inspector target at the supplied loopback port.
func Dial(ctx context.Context, port int) (*Conn, error) {
	c := &Conn{port: port}
	if _, err := c.getSession(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Conn) getSession(ctx context.Context) (*session, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	for ctx.Err() == nil {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return nil, unavailable("client closed", nil)
		}
		if s := c.current; s != nil {
			select {
			case <-s.done:
				c.current = nil
			default:
				c.mu.Unlock()
				return s, nil
			}
		}
		if dialing := c.dialing; dialing != nil {
			c.mu.Unlock()
			select {
			case <-dialing:
			case <-ctx.Done():
			}
			continue
		}
		c.dialing = make(chan struct{})
		c.mu.Unlock()

		s, err := dialSession(ctx, c.port)
		c.mu.Lock()
		close(c.dialing)
		c.dialing = nil
		if c.closed {
			c.mu.Unlock()
			if s != nil {
				s.stop(io.ErrClosedPipe)
			}
			return nil, unavailable("client closed", nil)
		}
		c.current = s
		c.mu.Unlock()
		return s, err
	}
	return nil, unavailable("connect", ctx.Err())
}

func dialSession(ctx context.Context, port int) (*session, error) {
	if port <= 0 || port > 65535 {
		return nil, unavailable("invalid debugger port", nil)
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	target, err := discoverTarget(ctx, addr)
	if err != nil {
		return nil, unavailable("discover target", err)
	}
	socket, err := dialWebSocket(ctx, addr, target)
	if err != nil {
		return nil, unavailable("WebSocket upgrade", err)
	}
	s := &session{
		socket:   socket,
		done:     make(chan struct{}),
		pending:  make(map[uint64]chan protocolReply),
		chatGate: make(chan struct{}, 1),
	}
	go s.readReplies()
	return s, nil
}

func discoverTarget(ctx context.Context, addr string) (*url.URL, error) {
	transport := &http.Transport{DisableKeepAlives: true}
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/json", nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("discovery returned %s", res.Status)
	}
	var targets []struct {
		Type string `json:"type"`
		URL  string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&targets); err != nil {
		return nil, err
	}
	for _, target := range targets {
		if target.Type == "node" {
			u, err := url.Parse(target.URL)
			if err != nil || u.Scheme != "ws" || u.Host != addr || u.User != nil || u.Fragment != "" {
				return nil, errors.New("invalid local debugger WebSocket URL")
			}
			return u, nil
		}
	}
	return nil, errors.New("no Node debugger target")
}

// Close releases the connection and disables reconnection.
func (c *Conn) Close() {
	c.mu.Lock()
	s := c.current
	c.current = nil
	c.closed = true
	c.mu.Unlock()
	if s != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, err := s.socket.writeFrame(ctx, opClose, nil); err == nil {
			select {
			case <-s.done:
			case <-ctx.Done():
			}
		}
		s.stop(io.ErrClosedPipe)
	}
}

func unavailable(operation string, cause error) error {
	if cause == nil {
		return fmt.Errorf("%w: %s", ErrUnavailable, operation)
	}
	return fmt.Errorf("%w: %s: %w", ErrUnavailable, operation, cause)
}

func (s *session) stop(err error) {
	s.once.Do(func() {
		s.mu.Lock()
		s.err = err
		close(s.done)
		if s.target != nil {
			close(s.target.done)
			s.target = nil
		}
		s.mu.Unlock()
		s.socket.conn.Close()
	})
}

func (s *session) invalidateTarget(target *Target) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.target == target {
		close(target.done)
		s.target = nil
	}
}

func (s *session) readReplies() {
	for {
		message, err := s.socket.readMessage()
		if err != nil {
			s.stop(err)
			return
		}
		var reply protocolReply
		if err := json.Unmarshal(message, &reply); err != nil || reply.ID == 0 {
			continue
		}
		s.mu.Lock()
		if waiting := s.pending[reply.ID]; waiting != nil {
			delete(s.pending, reply.ID)
			waiting <- reply
		}
		s.mu.Unlock()
	}
}

// Evaluate sends a Runtime.evaluate request and returns its by-value result.
// Calls can overlap. A request interrupted by a disconnect is never replayed.
// An InPage request targeting the cached chat is retried once if its wrapper
// reports that the renderer was already gone.
func (c *Conn) Evaluate(ctx context.Context, expr string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, evalTimeout)
	defer cancel()
	s, err := c.getSession(ctx)
	if err != nil {
		return nil, err
	}
	staleID, suffix := pageExpressionID(expr)
	targetsChat := staleID != 0 && int64(staleID) == s.chatID.Load()
	result, err := s.evaluate(ctx, expr)
	if !targetsChat || !isMissingWindow(err) {
		return result, err
	}
	id, refreshErr := s.selectChat(ctx, staleID, true)
	if refreshErr != nil {
		return nil, refreshErr
	}
	if id == 0 {
		return nil, err
	}
	result, err = s.evaluate(ctx, pageExpressionPrefix+strconv.Itoa(id)+suffix)
	if isMissingWindow(err) {
		_, _ = s.selectChat(ctx, id, false)
	}
	return result, err
}

func (s *session) evaluate(ctx context.Context, expr string) (json.RawMessage, error) {
	params := struct {
		Expression    string `json:"expression"`
		AwaitPromise  bool   `json:"awaitPromise"`
		ReturnByValue bool   `json:"returnByValue"`
	}{Expression: expr, AwaitPromise: true, ReturnByValue: true}
	reply, err := s.call(ctx, "Runtime.evaluate", params)
	if err != nil {
		return nil, err
	}
	result, err := reply.object()
	return result.Value, err
}

func (s *session) call(ctx context.Context, method string, params any) (runtimeReply, error) {
	var empty runtimeReply
	if err := ctx.Err(); err != nil {
		return empty, unavailable(method, err)
	}
	select {
	case <-s.done:
		return empty, unavailable("connection closed", s.err)
	default:
	}
	replies := make(chan protocolReply, 1)
	s.mu.Lock()
	s.nextID++
	id := s.nextID
	s.pending[id] = replies
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()

	request := struct {
		ID     uint64 `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params"`
	}{ID: id, Method: method, Params: params}
	message, err := json.Marshal(request)
	if err != nil {
		return empty, err
	}
	if sent, err := s.socket.writeFrame(ctx, opText, message); err != nil {
		// A context can expire while waiting for the write gate, before
		// touching the transport.
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			s.stop(err)
		}
		if sent {
			return empty, fmt.Errorf("%w: send %s: %w", ErrNoReply, method, err)
		}
		return empty, unavailable("send "+method, err)
	}

	var reply protocolReply
	select {
	case reply = <-replies:
	case <-ctx.Done():
		select {
		case reply = <-replies:
		default:
			return empty, fmt.Errorf("%w: %s: %w", ErrNoReply, method, ctx.Err())
		}
	case <-s.done:
		// A complete response may arrive immediately before the peer closes.
		select {
		case reply = <-replies:
		default:
			return empty, fmt.Errorf("%w: connection closed: %w", ErrNoReply, s.err)
		}
	}
	if details := reply.Result.ExceptionDetails; len(details) != 0 && string(details) != "null" {
		return empty, &EvalError{Details: details}
	}
	if reply.Error != nil {
		return empty, fmt.Errorf("CDP %s error %d: %s", method, reply.Error.Code, reply.Error.Message)
	}
	return reply.Result, nil
}
