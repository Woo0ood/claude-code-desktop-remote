package cdp

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	opContinuation = 0x0
	opText         = 0x1
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xa
	maxMessageSize = 64 << 20
)

type webSocket struct {
	conn      net.Conn
	reader    *bufio.Reader
	writeGate chan struct{}
	closeSent bool // Guarded by writeGate.
}

func dialWebSocket(ctx context.Context, addr string, target *url.URL) (*webSocket, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp4", addr)
	if err != nil {
		return nil, err
	}
	upgraded := false
	defer func() {
		if !upgraded {
			conn.Close()
		}
	}()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var nonce [16]byte
	rand.Read(nonce[:])
	key := base64.StdEncoding.EncodeToString(nonce[:])
	req := &http.Request{
		Method: http.MethodGet,
		URL:    target,
		Host:   addr,
		Header: http.Header{
			"Upgrade":               {"websocket"},
			"Connection":            {"Upgrade"},
			"Sec-WebSocket-Key":     {key},
			"Sec-WebSocket-Version": {"13"},
		},
	}
	if err := req.Write(conn); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, err
	}
	// RFC 6455 requires SHA-1 here for the handshake accept value.
	digest := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if res.StatusCode != http.StatusSwitchingProtocols ||
		!hasHeaderToken(res.Header, "Upgrade", "websocket") ||
		!hasHeaderToken(res.Header, "Connection", "upgrade") ||
		res.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(digest[:]) ||
		res.Header.Get("Sec-WebSocket-Extensions") != "" || res.Header.Get("Sec-WebSocket-Protocol") != "" {
		return nil, fmt.Errorf("invalid WebSocket upgrade response (%s)", res.Status)
	}
	if !stop() {
		return nil, ctx.Err()
	}
	upgraded = true
	return &webSocket{conn: conn, reader: reader, writeGate: make(chan struct{}, 1)}, nil
}

func hasHeaderToken(header http.Header, name, token string) bool {
	for _, value := range header.Values(name) {
		for part := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func (w *webSocket) readMessage() ([]byte, error) {
	var message []byte
	fragmented := false
	for {
		op, final, size, err := w.readHeader()
		if err != nil {
			return nil, err
		}
		switch op {
		case opText, opContinuation:
			if (op == opContinuation) != fragmented {
				return nil, errors.New("unexpected WebSocket data frame")
			}
			if size > maxMessageSize-len(message) {
				return nil, errors.New("WebSocket message exceeds size limit")
			}
			start := len(message)
			message = append(message, make([]byte, size)...)
			if _, err := io.ReadFull(w.reader, message[start:]); err != nil {
				return nil, err
			}
			if final {
				if !utf8.Valid(message) {
					return nil, errors.New("invalid UTF-8 in WebSocket text message")
				}
				return message, nil
			}
			fragmented = true
		case opPing, opPong, opClose:
			var data [125]byte
			payload := data[:size]
			if _, err := io.ReadFull(w.reader, payload); err != nil {
				return nil, err
			}
			if op == opPing {
				if err := w.writeControl(opPong, payload); err != nil {
					return nil, err
				}
			}
			if op == opClose {
				if len(payload) == 1 || (len(payload) >= 2 && !utf8.Valid(payload[2:])) {
					return nil, errors.New("invalid WebSocket close payload")
				}
				_ = w.writeControl(opClose, payload)
				return nil, io.EOF
			}
		default:
			return nil, fmt.Errorf("unsupported WebSocket opcode %#x", op)
		}
	}
}

func (w *webSocket) readHeader() (op byte, final bool, size int, err error) {
	var header [8]byte
	if _, err := io.ReadFull(w.reader, header[:2]); err != nil {
		return 0, false, 0, err
	}
	op = header[0] & 0x0f
	final = header[0]&0x80 != 0
	length := uint64(header[1] & 0x7f)
	if header[0]&0x70 != 0 || header[1]&0x80 != 0 || (op >= opClose && (!final || length > 125)) {
		return 0, false, 0, errors.New("invalid WebSocket frame header")
	}
	switch length {
	case 126:
		if _, err := io.ReadFull(w.reader, header[:2]); err != nil {
			return 0, false, 0, err
		}
		length = uint64(binary.BigEndian.Uint16(header[:2]))
		if length < 126 {
			return 0, false, 0, errors.New("non-minimal WebSocket frame length")
		}
	case 127:
		if _, err := io.ReadFull(w.reader, header[:8]); err != nil {
			return 0, false, 0, err
		}
		length = binary.BigEndian.Uint64(header[:8])
		if length < 65536 {
			return 0, false, 0, errors.New("non-minimal WebSocket frame length")
		}
	}
	if length > maxMessageSize {
		return 0, false, 0, errors.New("WebSocket frame exceeds size limit")
	}
	return op, final, int(length), nil
}

func (w *webSocket) writeControl(op byte, payload []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := w.writeFrame(ctx, op, payload)
	return err
}

func (w *webSocket) writeFrame(ctx context.Context, op byte, payload []byte) (sent bool, err error) {
	frame := make([]byte, 0, 14+len(payload))
	frame = append(frame, 0x80|op)
	switch {
	case len(payload) < 126:
		frame = append(frame, 0x80|byte(len(payload)))
	case len(payload) <= 65535:
		frame = binary.BigEndian.AppendUint16(append(frame, 0x80|126), uint16(len(payload)))
	default:
		frame = binary.BigEndian.AppendUint64(append(frame, 0x80|127), uint64(len(payload)))
	}
	var mask [4]byte
	rand.Read(mask[:])
	frame = append(frame, mask[:]...)
	for i, b := range payload {
		frame = append(frame, b^mask[i%len(mask)])
	}

	select {
	case w.writeGate <- struct{}{}:
		defer func() { <-w.writeGate }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if w.closeSent {
		return false, io.ErrClosedPipe
	}
	w.closeSent = op == opClose
	deadline, _ := ctx.Deadline()
	if err := w.conn.SetWriteDeadline(deadline); err != nil {
		return false, err
	}
	// Once a write starts, finish the frame or hit the socket deadline.
	// Interrupting a partial frame on cancellation would corrupt the stream.
	n, err := w.conn.Write(frame)
	if n != len(frame) && err == nil {
		err = io.ErrShortWrite
	}
	return n == len(frame), err
}
