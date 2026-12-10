// Package jmap is the JMAP server (RFC 8620 core, RFC 8621 mail and
// submission, RFC 8887 WebSocket). Every Mailsail mailbox a user is a
// member of is one JMAP account; its folders, messages and threads are the
// account's Mailbox, Email and Thread objects.
package jmap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Capabilities.
const (
	CapCore       = "urn:ietf:params:jmap:core"
	CapMail       = "urn:ietf:params:jmap:mail"
	CapSubmission = "urn:ietf:params:jmap:submission"
	CapVacation   = "urn:ietf:params:jmap:vacationresponse"
	CapWebSocket  = "urn:ietf:params:jmap:websocket"
)

// Limits announced in the session and enforced.
const (
	maxSizeUpload         = 50 << 20
	maxConcurrentUpload   = 4
	maxSizeRequest        = 10 << 20
	maxConcurrentRequests = 8
	maxCallsInRequest     = 32
	maxObjectsInGet       = 500
	maxObjectsInSet       = 500
	maxChanges            = 5000
	maxQueryLimit         = 1000
)

// Request is a JMAP request object.
type Request struct {
	Using       []string          `json:"using"`
	MethodCalls []Invocation      `json:"methodCalls"`
	CreatedIDs  map[string]string `json:"createdIds,omitempty"`
}

// Response is a JMAP response object.
type Response struct {
	MethodResponses []Invocation      `json:"methodResponses"`
	CreatedIDs      map[string]string `json:"createdIds,omitempty"`
	SessionState    string            `json:"sessionState"`
}

// Invocation is a method call or response: [name, arguments, callId].
type Invocation struct {
	Name   string
	Args   json.RawMessage
	CallID string
}

// MarshalJSON writes the invocation as a three-element array.
func (i Invocation) MarshalJSON() ([]byte, error) {
	args := i.Args
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	return json.Marshal([]any{i.Name, args, i.CallID})
}

// UnmarshalJSON reads a three-element array.
func (i *Invocation) UnmarshalJSON(b []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(b, &parts); err != nil || len(parts) != 3 {
		return fmt.Errorf("an invocation is [name, arguments, callId]")
	}
	if err := json.Unmarshal(parts[0], &i.Name); err != nil {
		return fmt.Errorf("method name: %w", err)
	}
	if err := json.Unmarshal(parts[2], &i.CallID); err != nil {
		return fmt.Errorf("call id: %w", err)
	}
	if t := bytes.TrimSpace(parts[1]); len(t) == 0 || t[0] != '{' {
		return fmt.Errorf("arguments must be an object")
	}
	i.Args = parts[1]
	return nil
}

// Problem is a request-level error (RFC 7807 problem details).
type Problem struct {
	Type   string `json:"type"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Limit  string `json:"limit,omitempty"`
}

// Request-level error types.
const (
	ProblemUnknownCapability = "urn:ietf:params:jmap:error:unknownCapability"
	ProblemNotJSON           = "urn:ietf:params:jmap:error:notJSON"
	ProblemNotRequest        = "urn:ietf:params:jmap:error:notRequest"
	ProblemLimit             = "urn:ietf:params:jmap:error:limit"
)

// MethodError is a method-level error ("error" response).
type MethodError struct {
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
}

func (e *MethodError) Error() string { return e.Type + ": " + e.Description }

func methodErr(typ, format string, args ...any) *MethodError {
	return &MethodError{Type: typ, Description: fmt.Sprintf(format, args...)}
}

// Method error types.
const (
	errAccountNotFound        = "accountNotFound"
	errAccountNotSupported    = "accountNotSupportedByMethod"
	errAccountReadOnly        = "accountReadOnly"
	errInvalidArguments       = "invalidArguments"
	errInvalidResultReference = "invalidResultReference"
	errForbidden              = "forbidden"
	errServerFail             = "serverFail"
	errUnknownMethod          = "unknownMethod"
	errCannotCalculateChanges = "cannotCalculateChanges"
	errAnchorNotFound         = "anchorNotFound"
	errUnsupportedSort        = "unsupportedSort"
	errUnsupportedFilter      = "unsupportedFilter"
	errRequestTooLarge        = "requestTooLarge"
	errStateMismatch          = "stateMismatch"
)

// SetError is the reason one object in a /set call was not changed.
type SetError struct {
	Type        string   `json:"type"`
	Description string   `json:"description,omitempty"`
	Properties  []string `json:"properties,omitempty"`
}

func setErr(typ, format string, args ...any) *SetError {
	return &SetError{Type: typ, Description: fmt.Sprintf(format, args...)}
}

func invalidProps(desc string, props ...string) *SetError {
	return &SetError{Type: "invalidProperties", Description: desc, Properties: props}
}

// resultReference is a back-reference to an earlier call's result.
type resultReference struct {
	ResultOf string `json:"resultOf"`
	Name     string `json:"name"`
	Path     string `json:"path"`
}

// resolveReferences replaces "#name" arguments with the values they point
// at in earlier responses.
func resolveReferences(args json.RawMessage, earlier []Invocation) (json.RawMessage, *MethodError) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(args, &m); err != nil {
		return nil, methodErr(errInvalidArguments, "arguments are not an object")
	}
	changed := false
	for k, v := range m {
		if !strings.HasPrefix(k, "#") {
			continue
		}
		name := k[1:]
		if _, both := m[name]; both {
			return nil, methodErr(errInvalidArguments, "both %q and %q given", name, k)
		}
		var ref resultReference
		if err := json.Unmarshal(v, &ref); err != nil || ref.ResultOf == "" {
			return nil, methodErr(errInvalidResultReference, "%s is not a result reference", k)
		}
		var target *Invocation
		for i := range earlier {
			if earlier[i].CallID == ref.ResultOf {
				target = &earlier[i]
			}
		}
		if target == nil || target.Name != ref.Name {
			return nil, methodErr(errInvalidResultReference, "no %s response with call id %q", ref.Name, ref.ResultOf)
		}
		var doc any
		if err := json.Unmarshal(target.Args, &doc); err != nil {
			return nil, methodErr(errInvalidResultReference, "unreadable result")
		}
		val, err := evalPointer(doc, ref.Path)
		if err != nil {
			return nil, methodErr(errInvalidResultReference, "%s: %v", ref.Path, err)
		}
		b, _ := json.Marshal(val)
		delete(m, k)
		m[name] = b
		changed = true
	}
	if !changed {
		return args, nil
	}
	out, _ := json.Marshal(m)
	return out, nil
}

// evalPointer evaluates a JSON Pointer with JMAP's "*" extension: "*" maps
// over an array and flattens arrays it produces (RFC 8620 §3.7).
func evalPointer(doc any, path string) (any, error) {
	if path == "" || path == "/" {
		if path == "" {
			return doc, nil
		}
	}
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("a path starts with /")
	}
	tokens := strings.Split(path[1:], "/")
	return walkPointer(doc, tokens)
}

func walkPointer(doc any, tokens []string) (any, error) {
	if len(tokens) == 0 {
		return doc, nil
	}
	tok := strings.ReplaceAll(strings.ReplaceAll(tokens[0], "~1", "/"), "~0", "~")
	switch v := doc.(type) {
	case map[string]any:
		next, ok := v[tok]
		if !ok {
			return nil, fmt.Errorf("no property %q", tok)
		}
		return walkPointer(next, tokens[1:])
	case []any:
		if tok == "*" {
			out := []any{}
			for _, item := range v {
				r, err := walkPointer(item, tokens[1:])
				if err != nil {
					return nil, err
				}
				if arr, ok := r.([]any); ok {
					out = append(out, arr...)
				} else {
					out = append(out, r)
				}
			}
			return out, nil
		}
		i, err := strconv.Atoi(tok)
		if err != nil || i < 0 || i >= len(v) {
			return nil, fmt.Errorf("no index %q", tok)
		}
		return walkPointer(v[i], tokens[1:])
	}
	return nil, fmt.Errorf("cannot descend into a value at %q", tok)
}
