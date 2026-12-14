// Persistent identities use the application's existing password controls.
for (const name of ['signon.rememberSignons', 'signon.autofillForms']) {
  Services.prefs.unlockPref(name);
  Services.prefs.setBoolPref(name, arguments[0]);
}
// Runs in Firefox's privileged browser window, outside website realms.
const { DownloadIntegration } = ChromeUtils.importESModule("resource://gre/modules/DownloadIntegration.sys.mjs");
const { NavigableManager } = ChromeUtils.importESModule("chrome://remote/content/shared/NavigableManager.sys.mjs");
const grants = new Map();
const events = [];
window.shanshuiManagement = {
  events,
  grant(id, urls) {
    const context = NavigableManager.getBrowsingContextById(id);
    const until = Date.now() + 30000;
    for (const url of urls) grants.set(context.top.id + '|' + url, until);
  }
};
// Handle only the application's registered commands in this browser window.
const shortcuts = arguments[1] || [];
window.addEventListener('keydown', event => {
  const browser = window.gBrowser.selectedBrowser;
  if (!event.isTrusted || event.metaKey || event.isComposing || !window.document.hasFocus() || window.document.activeElement !== browser) return;
  const mods = Number(event.ctrlKey) | (Number(event.shiftKey) << 1) | (Number(event.altKey) << 2);
  const binding = shortcuts.find(item => item.key === event.keyCode && item.mods === mods);
  if (!binding) return;
  event.preventDefault();
  event.stopImmediatePropagation();
  if (!event.repeat || !binding.singlePress) {
    events.push({type: 'shortcut', context: NavigableManager.getIdForBrowser(browser), command: binding.command});
  }
}, true);
const originalDownloadCheck = DownloadIntegration.shouldBlockForParentalControls;
DownloadIntegration.shouldBlockForParentalControls = async function(download) {
  const context = BrowsingContext.get(download.source.browsingContextId);
  const url = download.source.url;
  const key = (context?.top.id || 0) + '|' + url;
  const allowed = (grants.get(key) || 0) >= Date.now();
  grants.delete(key);
  if (!allowed) {
    events.push({type: 'download-blocked', url});
    return true;
  }
  return originalDownloadCheck.call(this, download);
};
window.gBrowser.tabContainer.addEventListener('TabAttrModified', event => {
  if (event.detail.changed.includes('image')) {
    events.push({type: 'favicon', context: NavigableManager.getIdForBrowser(event.target.linkedBrowser)});
  }
});

return true;
