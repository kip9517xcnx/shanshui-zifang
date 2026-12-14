# Third-party notice: WebView2 COM bindings

`internal/webview2/com` is a local copy of the generated WebView2 COM bindings from:

- Project: Wails v3
- Version: v3.1.0
- Source: `github.com/wailsapp/wails/v3/internal/webview2/pkg/webview2`
- License: MIT (see `LICENSE-wails` in this directory)

The package is copied because Go's `internal` import rule prevents this project from
importing Wails' internal package directly. It is used only as a thin Windows COM
adapter; it is not a public API of this project.

Local modifications:

1. Replaced the internal `doublecall` import path with
   `github.com/shanshuiapi/shanshui-zifang/internal/webview2/doublecall`.
2. Fixed `HWND` argument passing in
   `ICoreWebView2Environment.CreateCoreWebView2Controller` and
   `ICoreWebView2Environment10.CreateCoreWebView2ControllerWithOptions` /
   `CreateCoreWebView2CompositionControllerWithOptions`: `HWND` is passed by value,
   while the generated code passed a pointer.
3. Removed generated `_test.go` files from the copy.

If Wails later exposes a supported public WebView2 host API with multi-profile
support, this copy should be removed and replaced by that API.
