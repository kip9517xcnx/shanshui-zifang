//go:build windows

package browserhost

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

// Exercise the shipped tab-strip controls in a private, instrumented Gecko
// browser.xhtml. Widget events target this document without moving the OS cursor.
func TestStandaloneGeckoButtonHover(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable Windows desktop")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	s, err := mullvad.StartAutomation(ctx, mullvad.Options{Executable: filepath.Join(dir, "mullvadbrowser.exe"), ProfileDir: t.TempDir(), ProxyAddr: "127.0.0.1:1", KeepLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	resources, err := filepath.Abs(filepath.Join("..", "mullvad", "desktop"))
	if err != nil {
		t.Fatal(err)
	}
	const script = `
const base = 'resource://button-fixture/';
const dir = Cc['@mozilla.org/file/local;1'].createInstance(Ci.nsIFile);
dir.initWithPath(arguments[0]);
Services.io.getProtocolHandler('resource').QueryInterface(Ci.nsIResProtocolHandler)
  .setSubstitution('button-fixture', Services.io.newFileURI(dir));
const {installStandaloneWindow} = ChromeUtils.importESModule(base + 'StandaloneWindow.sys.mjs');
const {event} = ChromeUtils.importESModule('chrome://remote/content/shared/webdriver/Event.sys.mjs');
const html = 'http://www.w3.org/1999/xhtml';
const nav = document.createElementNS(html, 'div');
nav.id = 'shanshui-navigation';
document.getElementById('browser').before(nav);
const ui = installStandaloneWindow(window, {
  captionButtons: document.querySelector('#TabsToolbar > .titlebar-buttonbox-container'),
  selectedContext: () => null, selectContext: () => false, action() {}, navigationBar: {refresh() {}}
});
const strip = document.getElementById('shanshui-tabs');
const shadow = strip.shadowRoot;
const sheet = document.createElementNS(html, 'link');
sheet.rel = 'stylesheet';
sheet.href = base + 'StandaloneWindow.css';
const color = button => getComputedStyle(button).backgroundColor;
const glyph = button => getComputedStyle(button, '::before').transform;
const bounds = button => JSON.stringify(button.getBoundingClientRect().toJSON());
const colorTransition = button => button.getAnimations().find(a => a.transitionProperty === 'background-color');
const finish = button => {
  color(button); // Flush the style change before looking for new transitions.
  button.getAnimations({subtree: true}).forEach(animation => animation.finish());
};
const move = (x, y) => event.synthesizeMouseAtPoint(x, y, {type: 'mousemove', buttons: 0}, window);

return (async () => {
  // The automation runtime loads the same CSS under the test resource alias.
  await new Promise((resolve, reject) => {
    sheet.onload = resolve;
    sheet.onerror = () => reject(Error('failed to load button stylesheet'));
    shadow.querySelector('link').replaceWith(sheet);
  });
  const home = shadow.querySelector('.home-button');
  const add = shadow.querySelector('.tab-add');
  home.setAttribute('aria-pressed', 'true');
  for (const reduced of [false, true]) {
    Services.prefs.setIntPref('ui.prefersReducedMotion', Number(reduced));
    await new Promise(resolve => window.setTimeout(resolve, 80));
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches !== reduced) {
      throw Error('test motion preference did not apply');
    }
    for (const dark of [false, true]) {
      strip.toggleAttribute('data-dark', dark);
      for (const button of [home, add]) {
        const check = (ok, message) => {
          if (!ok) throw Error(button.className + ', dark=' + dark + ', reduced=' + reduced + ': ' + message);
        };
        const rect = button.getBoundingClientRect();
        const x = rect.right - 4, y = rect.top + rect.height / 2;
        await move(x, rect.bottom + 8);
        finish(button);
        const idle = color(button), hit = bounds(button);
        check(shadow.elementFromPoint(x, y) === button, 'button edge must accept input');

        await move(x, y);
        color(button);
        check(button.matches(':hover'), 'widget move did not hover the control');
        const transition = colorTransition(button);
        check(Boolean(transition) === !reduced, 'hover transition preference');
        let middle = idle;
        if (transition) {
          transition.pause();
          transition.currentTime = transition.effect.getTiming().duration / 2;
          middle = color(button);
        }
        finish(button);
        const hover = color(button);
        check(hover !== idle, 'hover face equals idle face');
        if (!reduced) check(middle !== idle && middle !== hover, 'no intermediate hover color');
        check((glyph(button) !== 'none') === !reduced, 'hover glyph motion preference');
        check(bounds(button) === hit && shadow.elementFromPoint(x, y) === button, 'hover shifted the hit area');

        // A synthetic press in this cloaked window does not activate Home.
        // Use the inspector for the pressed appearance only.
        window.InspectorUtils.addPseudoClassLock(button, ':active');
        finish(button);
        check(color(button) !== hover, 'missing pressed face');
        window.InspectorUtils.removePseudoClassLock(button, ':active');
        finish(button);
        await move(x, rect.bottom + 8);
        color(button);
        check(Boolean(colorTransition(button)) === !reduced, 'mouse-out transition preference');
        finish(button);
        check(color(button) === idle && glyph(button) === 'none', 'mouse-out must restore idle face and glyph');
      }
    }
  }
  ui.destroy();
  return 'passed';
})();`
	var result string
	if err := s.Chrome(ctx, script, []any{resources}, &result); err != nil {
		t.Fatal(err)
	}
	if result != "passed" {
		t.Fatal(result)
	}
}
