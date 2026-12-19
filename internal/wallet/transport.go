package wallet

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
)

// Only the bound route may resolve or dial the destination. A fresh TCP
// connection also makes route loss effective for the next request.
func routedClient(d chain.Dialer) (*http.Client, error) {
	if d == nil {
		return nil, errors.New("请先绑定链路")
	}
	t := &http.Transport{DialContext: d.DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: 10 * time.Second, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	return &http.Client{Transport: t, Timeout: 18 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

var errServiceOverloaded = errors.New("服务繁忙，请稍后刷新（HTTP 529）")

// A transport interruption can leave a broadcast's outcome unknown. Keep it
// distinct from a rejected transaction, wrong chain or mismatched receipt.
type nodeTransportError struct {
	error
	throttled bool
}

func (e nodeTransportError) Unwrap() error { return e.error }

func interruptedNodeRequest(err error) bool {
	var interrupted nodeTransportError
	return errors.As(err, &interrupted) && !errors.Is(err, context.Canceled)
}

type node struct {
	Network
	http *http.Client
}

func (c node) json(ctx context.Context, method, url string, body, out any) error {
	return c.read(ctx, method, url, body, func(r io.Reader) error { return json.NewDecoder(r).Decode(out) })
}
func (c node) read(ctx context.Context, method, url string, body any, decode func(io.Reader) error) error {
	if c.http == nil {
		return errors.New("链路尚未连接")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	c.authorizeAPI(req)
	res, err := c.http.Do(req)
	if err != nil {
		return nodeTransportError{error: fmt.Errorf("通过链路访问 %s 失败：%w", req.URL.Hostname(), errors.Unwrap(err))}
	}
	defer res.Body.Close()
	if res.StatusCode == 529 {
		return nodeTransportError{error: fmt.Errorf("%s %w", req.URL.Hostname(), errServiceOverloaded), throttled: true}
	}
	if res.StatusCode == http.StatusTooManyRequests {
		return nodeTransportError{error: fmt.Errorf("%s 服务繁忙，请稍后刷新（HTTP %d）", req.URL.Hostname(), res.StatusCode), throttled: true}
	}
	if (res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusUnauthorized) && (c.api.provider != "" || len(apiPresets(c.Network)) != 0) {
		return archiveReadError(res.StatusCode, fmt.Errorf("%s 拒绝访问（HTTP %d），请在钱包网络菜单的「API 节点」检查授权或更换服务", req.URL.Hostname(), res.StatusCode))
	}
	if res.StatusCode/100 != 2 {
		err := archiveReadError(res.StatusCode, fmt.Errorf("%s 返回 HTTP %d", req.URL.Hostname(), res.StatusCode))
		if res.StatusCode == http.StatusRequestTimeout || res.StatusCode/100 == 5 {
			return nodeTransportError{error: err}
		}
		return err
	}
	if err = decode(io.LimitReader(res.Body, 4<<20)); err != nil {
		invalid := errors.New("节点返回了无效数据")
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded) {
			return nodeTransportError{error: invalid}
		}
		return invalid
	}
	return nil
}
func (c node) rpcCall(ctx context.Context, method string, params []any, out any) error {
	url := c.rpc
	if c.api.jsonRPC != "" {
		url = c.api.jsonRPC
	} else if c.Tron {
		url += "/jsonrpc"
	}
	var reply struct {
		Result json.RawMessage
		Error  *struct {
			Code    int
			Message string
		}
	}
	if err := c.json(ctx, "POST", url, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, &reply); err != nil {
		return err
	}
	if reply.Error != nil {
		err := fmt.Errorf("节点拒绝 %s（%d）", method, reply.Error.Code)
		if method == "eth_getLogs" && isLogRangeLimit(reply.Error.Message) {
			return fmt.Errorf("%w：%w", err, errLogRangeLimit)
		}
		if method == "eth_getBlockByNumber" && isPrunedBlockMessage(reply.Error.Message) {
			return archiveUnavailable{err}
		}
		return err
	}
	if len(reply.Result) == 0 {
		return errors.New("节点未返回结果")
	}
	return json.Unmarshal(reply.Result, out)
}
func (c node) post(ctx context.Context, path string, body, out any) error {
	var raw json.RawMessage
	base := c.rpc
	if c.api.solidity != "" && strings.HasPrefix(path, "/walletsolidity/") {
		base = c.api.solidity
	}
	if err := c.json(ctx, "POST", base+path, body, &raw); err != nil {
		return err
	}
	var status struct{ Error string }
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &status) != nil || status.Error != "" {
		return errors.New("TRON 节点未返回有效结果")
	}
	return json.Unmarshal(raw, out)
}
