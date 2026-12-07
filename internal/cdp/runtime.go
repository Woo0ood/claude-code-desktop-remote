package cdp

import (
	"context"
	"encoding/json"
)

// RemoteObject describes an inspector value. ObjectID is scoped to the
// WebSocket that returned it.
type RemoteObject struct {
	Type        string          `json:"type"`
	Subtype     string          `json:"subtype"`
	Description string          `json:"description"`
	ObjectID    string          `json:"objectId"`
	Value       json.RawMessage `json:"value"`
}

type Property struct {
	Name  string       `json:"name"`
	Value RemoteObject `json:"value"`
}

type Properties struct {
	Own      []Property
	Internal []Property
}

type runtimeReply struct {
	Result             json.RawMessage `json:"result"`
	InternalProperties []Property      `json:"internalProperties"`
	ExceptionDetails   json.RawMessage `json:"exceptionDetails"`
}

func (r runtimeReply) object() (RemoteObject, error) {
	var object RemoteObject
	if len(r.Result) == 0 {
		return object, nil
	}
	err := json.Unmarshal(r.Result, &object)
	return object, err
}

// EvaluateObject evaluates a main-process expression and keeps the object in
// a group that the caller can release. Main-process handles survive renderer
// reselection and these commands always stay on the original WebSocket.
func (t *Target) EvaluateObject(ctx context.Context, expr, group string) (RemoteObject, error) {
	params := struct {
		Expression  string `json:"expression"`
		ObjectGroup string `json:"objectGroup"`
	}{Expression: expr, ObjectGroup: group}
	reply, err := t.runtime(ctx, "Runtime.evaluate", params)
	if err != nil {
		return RemoteObject{}, err
	}
	return reply.object()
}

// GetProperties retrieves data descriptors and inspector internal properties.
func (t *Target) GetProperties(ctx context.Context, objectID string) (Properties, error) {
	params := struct {
		ObjectID      string `json:"objectId"`
		OwnProperties bool   `json:"ownProperties"`
	}{ObjectID: objectID, OwnProperties: true}
	reply, err := t.runtime(ctx, "Runtime.getProperties", params)
	if err != nil {
		return Properties{}, err
	}
	props := Properties{Internal: reply.InternalProperties}
	err = json.Unmarshal(reply.Result, &props.Own)
	return props, err
}

// CallFunctionOn sends an explicit debugger function on a remote object and
// returns its by-value result. The client never replays the command.
func (t *Target) CallFunctionOn(ctx context.Context, objectID, declaration string) (json.RawMessage, error) {
	params := struct {
		ObjectID            string `json:"objectId"`
		FunctionDeclaration string `json:"functionDeclaration"`
		ReturnByValue       bool   `json:"returnByValue"`
	}{ObjectID: objectID, FunctionDeclaration: declaration, ReturnByValue: true}
	reply, err := t.runtime(ctx, "Runtime.callFunctionOn", params)
	if err != nil {
		return nil, err
	}
	object, err := reply.object()
	return object.Value, err
}

func (t *Target) ReleaseObjectGroup(ctx context.Context, group string) error {
	params := struct {
		ObjectGroup string `json:"objectGroup"`
	}{ObjectGroup: group}
	_, err := t.runtime(ctx, "Runtime.releaseObjectGroup", params)
	return err
}

func (t *Target) runtime(ctx context.Context, method string, params any) (runtimeReply, error) {
	ctx, cancel := context.WithTimeout(ctx, evalTimeout)
	defer cancel()
	return t.session.call(ctx, method, params)
}
