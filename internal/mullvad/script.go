package mullvad

import (
	"context"
	"encoding/json"
	"fmt"
)

type remoteValue struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// Execute preserves the script completion value without invoking the page's
// eval function, which privacy extensions can replace or block.
func (s *Session) Execute(ctx context.Context, id, script string) (json.RawMessage, error) {
	var reply struct {
		Type             string          `json:"type"`
		Result           remoteValue     `json:"result"`
		ExceptionDetails json.RawMessage `json:"exceptionDetails"`
	}
	err := s.Call(ctx, "script.evaluate", map[string]any{"expression": script, "target": map[string]any{"context": id}, "awaitPromise": true}, &reply)
	if err != nil {
		return nil, err
	}
	if reply.Type == "exception" {
		return nil, fmt.Errorf("Mullvad 页面脚本执行失败：%s", reply.ExceptionDetails)
	}
	value, err := reply.Result.jsonValue()
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func (v remoteValue) jsonValue() (any, error) {
	switch v.Type {
	case "string", "boolean", "number":
		if v.Type == "number" && len(v.Value) > 0 && v.Value[0] == '"' {
			return nil, nil
		}
		var value any
		err := json.Unmarshal(v.Value, &value)
		return value, err
	case "array":
		var values []remoteValue
		if err := json.Unmarshal(v.Value, &values); err != nil {
			return nil, err
		}
		out := make([]any, 0, len(values))
		for _, value := range values {
			item, err := value.jsonValue()
			if err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		return out, nil
	case "object":
		if len(v.Value) == 0 {
			return nil, nil
		}
		var fields [][2]json.RawMessage
		if err := json.Unmarshal(v.Value, &fields); err != nil {
			return nil, err
		}
		out := make(map[string]any, len(fields))
		for _, field := range fields {
			var key string
			if err := json.Unmarshal(field[0], &key); err != nil {
				return nil, err
			}
			var value remoteValue
			if err := json.Unmarshal(field[1], &value); err != nil {
				return nil, err
			}
			item, err := value.jsonValue()
			if err != nil {
				return nil, err
			}
			out[key] = item
		}
		return out, nil
	default:
		return nil, nil
	}
}
