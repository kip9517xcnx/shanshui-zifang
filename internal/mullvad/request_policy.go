package mullvad

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed request_policy.js
var requestPolicyScript string

const requestPolicyChannel = "shanshui-request-policy"
const RequestPolicyEvent = "shanshui.authorizeRequest"

// GuardRequests makes the tab's HTTP(S) policy participate in the same blocking
// WebRequest dispatch as the bundled privacy extensions. A second BiDi pause
// on the same channel can leave a parallel script download suspended.
func (s *Session) GuardRequests(ctx context.Context, tab string) error {
	var result struct {
		Type             string
		ExceptionDetails struct{ Text string }
	}
	err := s.Call(ctx, "script.callFunction", map[string]any{
		"target":              map[string]string{"context": s.chromeContext},
		"functionDeclaration": requestPolicyScript,
		"arguments": []any{
			map[string]any{"type": "channel", "value": map[string]string{"channel": requestPolicyChannel}},
			map[string]string{"type": "string", "value": tab},
		},
		"awaitPromise": false,
	}, &result)
	if err != nil {
		return err
	}
	if result.Type != "success" {
		return fmt.Errorf("安装浏览器请求策略失败（%s）：%s", result.Type, result.ExceptionDetails.Text)
	}
	return nil
}

func (s *Session) ResolveRequest(ctx context.Context, tab, request string, allow bool) error {
	if s.Interactive() {
		return s.Call(ctx, "request.decide", map[string]any{"context": tab, "request": request, "allow": allow}, nil)
	}
	return s.Chrome(ctx, `window.shanshuiManagement.requestDecisions?.get(arguments[0])?.(arguments[1], arguments[2]); return true;`, []any{tab, request, allow}, nil)
}

// Only the privileged browser window owns the channel that can request a policy decision.
func (e Event) decodePolicyMessage(chromeContext string) (Event, bool) {
	if e.Method != "script.message" {
		return e, true
	}
	var message struct {
		Channel string
		Source  struct{ Context string }
		Data    struct{ Type, Value string }
	}
	if json.Unmarshal(e.Params, &message) != nil {
		return Event{}, false
	}
	if message.Channel != requestPolicyChannel {
		return e, true
	}
	if chromeContext == "" || message.Source.Context != chromeContext || message.Data.Type != "string" {
		return Event{}, false
	}
	return Event{Method: RequestPolicyEvent, Params: json.RawMessage(message.Data.Value)}, true
}
