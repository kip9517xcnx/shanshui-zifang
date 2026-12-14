//go:build windows

package browserhost

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// The routing proxy used by the WebView2 tests must forward arbitrary hosts to
// its target, not just the target's own address.
func TestRoutingProxyServesExternalHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok:" + r.URL.Path))
	}))
	defer server.Close()
	proxyAddr := startRoutingProxy(t, server.Listener.Addr().String())
	proxyURL, err := url.Parse("http://" + proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	defer client.CloseIdleConnections()
	response, err := client.Get("http://blank.test/blank")
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("proxy status = %d", response.StatusCode)
	}
}
