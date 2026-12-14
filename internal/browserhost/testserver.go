//go:build windows

package browserhost

import (
	"fmt"
	"net"
	"net/http"
	"time"
)

type pageReport struct {
	Phase         string
	Profile       string
	Cookie        string
	UA            string
	Wails         string
	WebDriver     string
	ChromeWebview string
	Hardware      string
	WebGL         string
	Canvas        string
	Language      string
}

type testServer struct {
	baseURL string
	reports chan pageReport
	srv     *http.Server
}

func startTestServer() (*testServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &testServer{
		baseURL: "http://" + ln.Addr().String(),
		reports: make(chan pageReport, 16),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>browserhost test</title></head><body>
<p id="status">running</p>
<script>
(() => {
  const params = new URLSearchParams(location.search);
  const phase = params.get('phase') || 'probe';
  const profile = params.get('profile') || '';
  if (phase === 'set') {
    document.cookie = 'shanshui_profile=' + encodeURIComponent(profile) + '; path=/; SameSite=Lax';
  }
  setTimeout(async () => {
    try {
      const canvasHash = (() => {
        const canvas = document.createElement('canvas');
        canvas.width = 8;
        canvas.height = 8;
        const ctx = canvas.getContext('2d');
        if (!ctx) return '';
        ctx.fillStyle = '#123456';
        ctx.fillRect(0, 0, 8, 8);
        const data = ctx.getImageData(0, 0, 8, 8).data;
        let hash = 0;
        for (let i = 0; i < data.length; i++) hash = (hash * 31 + data[i]) >>> 0;
        return String(hash);
      })();
      const webgl = (() => {
        const gl = document.createElement('canvas').getContext('webgl');
        return gl ? String(gl.getParameter(37445)) + '|' + String(gl.getParameter(37446)) : '';
      })();
      const chromeWebview = typeof window.chrome === 'undefined' ? 'no-chrome' : typeof window.chrome.webview;
      const url = '/report?phase=' + encodeURIComponent(phase) +
        '&profile=' + encodeURIComponent(profile) +
        '&cookie=' + encodeURIComponent(document.cookie) +
        '&ua=' + encodeURIComponent(navigator.userAgent) +
        '&wails=' + encodeURIComponent([typeof window.wails, typeof window._wails, chromeWebview].join(',')) +
        '&webdriver=' + encodeURIComponent(String(navigator.webdriver)) +
        '&chromewebview=' + encodeURIComponent(chromeWebview) +
        '&hardware=' + encodeURIComponent(String(navigator.hardwareConcurrency)) +
        '&webgl=' + encodeURIComponent(webgl) +
        '&canvas=' + encodeURIComponent(canvasHash) +
        '&language=' + encodeURIComponent(navigator.language);
      await fetch(url, { cache: 'no-store' });
      document.getElementById('status').textContent = 'reported';
    } catch (e) {
      document.getElementById('status').textContent = 'error: ' + e;
    }
  }, 300);
})();
</script>
</body></html>`)
	})
	mux.HandleFunc("/report", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		select {
		case s.reports <- pageReport{
			Phase:         q.Get("phase"),
			Profile:       q.Get("profile"),
			Cookie:        q.Get("cookie"),
			UA:            q.Get("ua"),
			Wails:         q.Get("wails"),
			WebDriver:     q.Get("webdriver"),
			ChromeWebview: q.Get("chromewebview"),
			Hardware:      q.Get("hardware"),
			WebGL:         q.Get("webgl"),
			Canvas:        q.Get("canvas"),
			Language:      q.Get("language"),
		}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := &http.Server{Handler: mux}
	s.srv = srv
	go srv.Serve(ln)
	return s, nil
}

func (s *testServer) url(profile, phase string) string {
	return fmt.Sprintf("%s/page?profile=%s&phase=%s", s.baseURL, profile, phase)
}

func (s *testServer) waitReport(phase, profile string, timeout time.Duration) (pageReport, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case report := <-s.reports:
			if report.Phase == phase && report.Profile == profile {
				return report, nil
			}
		default:
			if !pumpOnce() {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	return pageReport{}, fmt.Errorf("timeout waiting for %s/%s report", phase, profile)
}
