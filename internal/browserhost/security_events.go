//go:build windows

package browserhost

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"maps"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
	"golang.org/x/sys/windows"
)

type newWindowHandler struct {
	page *Page
}

type externalSchemeHandler struct {
	page *Page
}

type webMessageHandler struct {
	page *Page
}

func (h *webMessageHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *webMessageHandler) AddRef() uintptr  { return 1 }
func (h *webMessageHandler) Release() uintptr { return 1 }

func (h *webMessageHandler) WebMessageReceived(_ *com.ICoreWebView2, args *com.ICoreWebView2WebMessageReceivedEventArgs) uintptr {
	if h == nil || h.page == nil {
		return 0
	}
	raw, err := args.GetWebMessageAsJson()
	if err != nil {
		return 0
	}
	var message struct {
		Type     string `json:"type"`
		Marker   string `json:"marker"`
		Restore  bool   `json:"restore"`
		Remember bool   `json:"remember"`
	}
	if json.Unmarshal([]byte(raw), &message) != nil {
		return 0
	}
	switch message.Type {
	case "session-restore":
		h.page.handleSessionRestoreChoice(message.Restore, message.Remember)
	case "home-open":
		// Only the selected internal start document can open one of its entries.
		if h.page.siteName != "__home__" || !strings.HasPrefix(message.Marker, homeOpenMarker+"?") {
			return 0
		}
		source, err := args.GetSource()
		if err != nil || source != "about:blank" {
			return 0
		}
		if w := h.page.host.tunnelWindows[h.page.tunnelID]; w != nil && !w.browserOperationsPaused() && w.activeTab() != nil && w.activeTab().page == h.page {
			h.page.handleHomeOpenMarker(message.Marker)
		}
	}
	return 0
}

func (h *externalSchemeHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *externalSchemeHandler) AddRef() uintptr  { return 1 }
func (h *externalSchemeHandler) Release() uintptr { return 1 }

func (h *externalSchemeHandler) LaunchingExternalUriScheme(_ *com.ICoreWebView2, args *com.ICoreWebView2LaunchingExternalUriSchemeEventArgs) uintptr {
	if h == nil || h.page == nil {
		return 0
	}
	uri, _ := args.GetUri()
	_ = args.PutCancel(true)
	switch {
	case strings.HasPrefix(uri, domainDecisionPrefix):
		h.page.handleDomainDecisionURI(uri)
	case strings.HasPrefix(uri, sessionRestorePrefix):
		h.page.handleSessionRestoreURI(uri)
	}
	return 0
}

func (h *newWindowHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *newWindowHandler) AddRef() uintptr  { return 1 }
func (h *newWindowHandler) Release() uintptr { return 1 }

func (h *newWindowHandler) NewWindowRequested(_ *com.ICoreWebView2, args *com.ICoreWebView2NewWindowRequestedEventArgs) uintptr {
	if h == nil || h.page == nil || h.page.host == nil {
		return 0
	}
	target, _ := args.GetUri()
	_ = args.PutHandled(true)
	userInitiated, _ := args.GetIsUserInitiated()
	if !userInitiated {
		h.page.host.recordBlocked(target, "无用户手势的新窗口已阻断")
		return 0
	}
	parsed, err := url.Parse(target)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		h.page.host.recordBlocked(target, "新窗口已阻断")
		return 0
	}
	window := h.page.host.tunnelWindows[h.page.tunnelID]
	if window == nil {
		h.page.host.recordBlocked(target, "新窗口已阻断：浏览器窗口不存在")
		return 0
	}
	opts := h.page.childTabOptions()
	if allowed, _ := h.page.policy.Allows(target); allowed {
		window.queuePopup(popupRequest{name: "新标签 · " + parsed.Hostname(), url: target, opts: opts})
		return 0
	}
	if !h.page.allowExternal || !shouldPromptDomain(parsed) {
		h.page.host.recordBlocked(target, "新窗口已阻断")
		return 0
	}
	// Seed the new tab's policy from the opener and let NavigationStarting
	// produce the normal one-time/permanent/deny prompt.
	opts.PolicyURL = h.page.policy.Origin()
	window.queuePopup(popupRequest{name: "外部 · " + parsed.Hostname(), url: target, opts: opts})
	return 0
}

type permissionHandler struct {
	page *Page
}

func (h *permissionHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *permissionHandler) AddRef() uintptr  { return 1 }
func (h *permissionHandler) Release() uintptr { return 1 }

func (h *permissionHandler) PermissionRequested(_ *com.ICoreWebView2, args *com.ICoreWebView2PermissionRequestedEventArgs) uintptr {
	if h == nil || h.page == nil {
		return 0
	}
	target, _ := args.GetUri()
	kind, _ := args.GetPermissionKind()
	if h.page.allowsPermission(kind) {
		_ = args.PutState(com.COREWEBVIEW2_PERMISSION_STATE_ALLOW)
		return 0
	}
	_ = args.PutState(com.COREWEBVIEW2_PERMISSION_STATE_DENY)
	reason := "权限请求已拒绝: " + permissionName(kind)
	h.page.host.recordBlocked(target, reason)
	return 0
}

func permissionSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "camera":
			out["camera"] = true
		case "microphone", "mic":
			out["microphone"] = true
		case "geolocation", "geo":
			out["geolocation"] = true
		case "notifications", "notification":
			out["notifications"] = true
		case "clipboard", "clipboardread", "clipboard_read":
			out["clipboard"] = true
		}
	}
	return out
}

func (p *Page) allowsPermission(kind com.COREWEBVIEW2_PERMISSION_KIND) bool {
	if p == nil || len(p.allowedPermissions) == 0 {
		return false
	}
	switch kind {
	case com.COREWEBVIEW2_PERMISSION_KIND_CAMERA:
		return p.allowedPermissions["camera"]
	case com.COREWEBVIEW2_PERMISSION_KIND_MICROPHONE:
		return p.allowedPermissions["microphone"]
	case com.COREWEBVIEW2_PERMISSION_KIND_GEOLOCATION:
		return p.allowedPermissions["geolocation"]
	case com.COREWEBVIEW2_PERMISSION_KIND_NOTIFICATIONS:
		return p.allowedPermissions["notifications"]
	case com.COREWEBVIEW2_PERMISSION_KIND_CLIPBOARD_READ:
		return p.allowedPermissions["clipboard"]
	}
	return false
}

// SetPermissions applies a changed site permission allowlist to an open tab.
func (p *Page) SetPermissions(values []string) error {
	if p == nil {
		return nil
	}
	next := permissionSet(values)
	if !maps.Equal(p.allowedPermissions, next) {
		p.permissions = append([]string(nil), values...)
		p.allowedPermissions = next
		if p.remote != nil {
			p.remote.policyApplied = false
		}
	}
	return p.ensurePermissionPolicy()
}

type downloadHandler struct {
	page *Page
}

func (h *downloadHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *downloadHandler) AddRef() uintptr  { return 1 }
func (h *downloadHandler) Release() uintptr { return 1 }

func (h *downloadHandler) DownloadStarting(_ *com.ICoreWebView2, args *com.ICoreWebView2DownloadStartingEventArgs) uintptr {
	if h == nil || h.page == nil {
		return 0
	}
	target, _ := args.GetResultFilePath()
	uri := ""
	if operation, err := args.GetDownloadOperation(); err == nil && operation != nil {
		uri, _ = operation.GetUri()
		operation.Vtbl.Release.Call(uintptr(unsafe.Pointer(operation)))
	}
	if h.page.saveGrant.consume(uri, time.Now()) {
		// User-initiated save (right-click "Save image as" / "Save link as"
		// or the page Save As UI): keep the download and its native Save As
		// dialog. Handled only hides the default download flyout.
		_ = args.PutHandled(true)
		if window := h.page.host.tunnelWindows[h.page.tunnelID]; window != nil {
			name := filepath.Base(target)
			if name == "" || name == "." {
				name = "文件"
			}
			window.showCredentialNotice("正在保存："+name, true)
		}
		return 0
	}
	_ = args.PutCancel(true)
	_ = args.PutHandled(true)
	h.page.host.recordBlocked(target, "下载已阻断")
	return 0
}

// contextMenuHandler keeps the default WebView2 context menu and only
// remembers what the user right-clicked, so the following "Save image as" /
// "Save link as" download can be told apart from a page-initiated download.
type contextMenuHandler struct {
	page *Page
}

func (h *contextMenuHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *contextMenuHandler) AddRef() uintptr  { return 1 }
func (h *contextMenuHandler) Release() uintptr { return 1 }

func (h *contextMenuHandler) ContextMenuRequested(_ *com.ICoreWebView2, args *com.ICoreWebView2ContextMenuRequestedEventArgs) uintptr {
	if h == nil || h.page == nil || args == nil {
		return 0
	}
	target, err := args.GetContextMenuTarget()
	if err != nil || target == nil {
		return 0
	}
	defer target.Vtbl.Release.Call(uintptr(unsafe.Pointer(target)))
	var uris []string
	if ok, _ := target.GetHasSourceUri(); ok {
		if uri, err := target.GetSourceUri(); err == nil {
			uris = append(uris, uri)
		}
	}
	if ok, _ := target.GetHasLinkUri(); ok {
		if uri, err := target.GetLinkUri(); err == nil {
			uris = append(uris, uri)
		}
	}
	h.page.saveGrant.grantURIs(time.Now(), uris...)
	return 0
}

// saveAsUIHandler only observes the page Save As UI (Ctrl+S / "Save as").
// It never cancels or suppresses the native dialog; it just marks the next
// download as user-initiated.
type saveAsUIHandler struct {
	page *Page
}

func (h *saveAsUIHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *saveAsUIHandler) AddRef() uintptr  { return 1 }
func (h *saveAsUIHandler) Release() uintptr { return 1 }

func (h *saveAsUIHandler) SaveAsUIShowing(_ *com.ICoreWebView2, _ *com.ICoreWebView2SaveAsUIShowingEventArgs) uintptr {
	if h == nil || h.page == nil {
		return 0
	}
	h.page.saveGrant.grantPageSave(time.Now())
	return 0
}

type scriptDialogHandler struct {
	page *Page
}

type certificateErrorHandler struct {
	page *Page
}

func (h *certificateErrorHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *certificateErrorHandler) AddRef() uintptr  { return 1 }
func (h *certificateErrorHandler) Release() uintptr { return 1 }

func (h *certificateErrorHandler) ServerCertificateErrorDetected(_ *com.ICoreWebView2, args *com.ICoreWebView2ServerCertificateErrorDetectedEventArgs) uintptr {
	if h == nil || h.page == nil {
		return 0
	}
	target, _ := args.GetRequestUri()
	_ = args.PutAction(com.COREWEBVIEW2_SERVER_CERTIFICATE_ERROR_ACTION_CANCEL)
	h.page.host.recordBlocked(target, "证书错误已阻断")
	return 0
}

type basicAuthHandler struct {
	page *Page
}

func (h *basicAuthHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *basicAuthHandler) AddRef() uintptr  { return 1 }
func (h *basicAuthHandler) Release() uintptr { return 1 }

func (h *basicAuthHandler) BasicAuthenticationRequested(_ *com.ICoreWebView2, args *com.ICoreWebView2BasicAuthenticationRequestedEventArgs) uintptr {
	if h == nil || h.page == nil {
		return 0
	}
	target, _ := args.GetUri()
	_ = args.PutCancel(true)
	h.page.host.recordBlocked(target, "Basic Auth 已阻断")
	return 0
}

type scriptInjectionHandler struct{}

func (h *scriptInjectionHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *scriptInjectionHandler) AddRef() uintptr  { return 1 }
func (h *scriptInjectionHandler) Release() uintptr { return 1 }
func (h *scriptInjectionHandler) AddScriptToExecuteOnDocumentCreatedCompleted(uintptr, string) uintptr {
	return 0
}

const privacyGuardScript = `(() => {  const reject = () => Promise.reject(new DOMException('WebRTC blocked by ShanShui', 'NotAllowedError'));
  try {
    Object.defineProperty(window, 'RTCPeerConnection', { value: function () { throw new DOMException('WebRTC blocked by ShanShui', 'NotAllowedError'); }, writable: false, configurable: false });
  } catch (_) {}
  try {
    Object.defineProperty(window, 'webkitRTCPeerConnection', { value: function () { throw new DOMException('WebRTC blocked by ShanShui', 'NotAllowedError'); }, writable: false, configurable: false });
  } catch (_) {}
  if (navigator.mediaDevices) {
    try {
      Object.defineProperty(navigator.mediaDevices, 'getUserMedia', { value: reject, writable: false, configurable: false });
    } catch (_) {}
    try {
      Object.defineProperty(navigator.mediaDevices, 'getDisplayMedia', { value: reject, writable: false, configurable: false });
    } catch (_) {}
  }
})();`

// fingerprintSeed is stable for a tunnel so repeated visits and tabs share the
// same persona. Different tunnels get different seeds.
func fingerprintSeed(identity, site string) uint32 {
	h := fnv.New32a()
	if identity != "" {
		_, _ = h.Write([]byte("tunnel:" + identity))
	} else {
		_, _ = h.Write([]byte("site:" + site))
	}
	return h.Sum32()
}

func fingerprintGuardScript(seed uint32) string {
	return `(() => {
  const seed = ` + strconv.FormatUint(uint64(seed), 10) + `;
  try { Object.defineProperty(navigator, 'webdriver', { get: () => false, configurable: true }); } catch (_) {}
  try {
    if (window.chrome) {
      try { delete window.chrome.webview; } catch (_) {
        try { Object.defineProperty(window.chrome, 'webview', { value: undefined, configurable: true }); } catch (__) {}
      }
    }
  } catch (_) {}
  const vendors = [
    ['Google Inc. (NVIDIA)', 'ANGLE (NVIDIA, NVIDIA GeForce GTX 1660 Direct3D11 vs_5_0 ps_5_0, D3D11)'],
    ['Google Inc. (Intel)', 'ANGLE (Intel, Intel(R) UHD Graphics 630 Direct3D11 vs_5_0 ps_5_0, D3D11)'],
    ['Google Inc. (AMD)', 'ANGLE (AMD, AMD Radeon RX 580 Direct3D11 vs_5_0 ps_5_0, D3D11)'],
    ['Google Inc. (NVIDIA)', 'ANGLE (NVIDIA, NVIDIA GeForce RTX 3060 Direct3D11 vs_5_0 ps_5_0, D3D11)']
  ];
  const vendor = vendors[seed % vendors.length];
  const patchGL = (proto) => {
    if (!proto || !proto.getParameter) return;
    const original = proto.getParameter;
    proto.getParameter = function (parameter) {
      if (parameter === 37445) return vendor[0];
      if (parameter === 37446) return vendor[1];
      return original.call(this, parameter);
    };
  };
  try { patchGL(window.WebGLRenderingContext && WebGLRenderingContext.prototype); } catch (_) {}
  try { patchGL(window.WebGL2RenderingContext && WebGL2RenderingContext.prototype); } catch (_) {}
  try {
    Object.defineProperty(navigator, 'hardwareConcurrency', { get: () => [8, 12, 16][seed % 3], configurable: true });
  } catch (_) {}
  try {
    Object.defineProperty(navigator, 'deviceMemory', { get: () => 8, configurable: true });
  } catch (_) {}
  try {
    const original = CanvasRenderingContext2D.prototype.getImageData;
    CanvasRenderingContext2D.prototype.getImageData = function () {
      const image = original.apply(this, arguments);
      try {
        const data = image && image.data;
        if (data && data.length >= 4) {
          const index = ((seed % (data.length / 4)) | 0) * 4;
          data[index] = (data[index] + 1 + (seed % 3)) & 255;
        }
      } catch (_) {}
      return image;
    };
  } catch (_) {}
  try {
    const seen = new WeakSet();
    const original = AudioBuffer.prototype.getChannelData;
    AudioBuffer.prototype.getChannelData = function (channel) {
      const data = original.call(this, channel);
      try {
        if (data && data.length > 0 && !seen.has(this)) {
          seen.add(this);
          const index = (seed % data.length) | 0;
          data[index] = data[index] + ((seed % 7) - 3) * 1e-7;
        }
      } catch (_) {}
      return data;
    };
  } catch (_) {}
})();`
}

const filePickerGuardScript = `(() => {  const blocked = () => Promise.reject(new DOMException('File picker blocked by ShanShui', 'NotAllowedError'));
  for (const name of ['showOpenFilePicker', 'showSaveFilePicker', 'showDirectoryPicker']) {
    try {
      Object.defineProperty(window, name, { value: blocked, writable: false, configurable: false });
    } catch (_) {
      try { window[name] = blocked; } catch (_) {}
    }
  }
  document.addEventListener('click', (event) => {
    const target = event.target;
    if (target && target.tagName === 'INPUT' && target.type === 'file') {
      event.preventDefault();
      event.stopPropagation();
    }
  }, true);
})();`

func (h *scriptDialogHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *scriptDialogHandler) AddRef() uintptr  { return 1 }
func (h *scriptDialogHandler) Release() uintptr { return 1 }

func (h *scriptDialogHandler) ScriptDialogOpening(_ *com.ICoreWebView2, args *com.ICoreWebView2ScriptDialogOpeningEventArgs) uintptr {
	if h == nil || h.page == nil {
		return 0
	}
	target, _ := args.GetUri()
	kind, _ := args.GetKind()
	// Registering the handler suppresses the default dialog unless Accept is
	// called. Returning without Accept is the fail-closed behavior.
	h.page.host.recordBlocked(target, "脚本弹窗已阻断: "+scriptDialogName(kind))
	return 0
}

func permissionName(kind com.COREWEBVIEW2_PERMISSION_KIND) string {
	switch kind {
	case com.COREWEBVIEW2_PERMISSION_KIND_MICROPHONE:
		return "麦克风"
	case com.COREWEBVIEW2_PERMISSION_KIND_CAMERA:
		return "摄像头"
	case com.COREWEBVIEW2_PERMISSION_KIND_GEOLOCATION:
		return "定位"
	case com.COREWEBVIEW2_PERMISSION_KIND_NOTIFICATIONS:
		return "通知"
	case com.COREWEBVIEW2_PERMISSION_KIND_CLIPBOARD_READ:
		return "剪贴板读取"
	case com.COREWEBVIEW2_PERMISSION_KIND_FILE_READ_WRITE:
		return "文件读写"
	case com.COREWEBVIEW2_PERMISSION_KIND_AUTOPLAY:
		return "自动播放"
	default:
		return fmt.Sprintf("其他(%d)", kind)
	}
}

func scriptDialogName(kind com.COREWEBVIEW2_SCRIPT_DIALOG_KIND) string {
	switch kind {
	case com.COREWEBVIEW2_SCRIPT_DIALOG_KIND_ALERT:
		return "alert"
	case com.COREWEBVIEW2_SCRIPT_DIALOG_KIND_CONFIRM:
		return "confirm"
	case com.COREWEBVIEW2_SCRIPT_DIALOG_KIND_PROMPT:
		return "prompt"
	case com.COREWEBVIEW2_SCRIPT_DIALOG_KIND_BEFOREUNLOAD:
		return "beforeunload"
	default:
		return fmt.Sprintf("other(%d)", kind)
	}
}
