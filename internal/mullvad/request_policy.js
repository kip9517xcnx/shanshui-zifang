(send, context) => {
  const { WebRequest } = ChromeUtils.importESModule('resource://gre/modules/WebRequest.sys.mjs');
  const { ExtensionParent } = ChromeUtils.importESModule('resource://gre/modules/ExtensionParent.sys.mjs');
  const { NavigableManager } = ChromeUtils.importESModule('chrome://remote/content/shared/NavigableManager.sys.mjs');
  const browser = NavigableManager.getBrowsingContextById(context)?.top.embedderElement;
  const tab = browser && window.gBrowser.getTabForBrowser(browser);
  if (!tab) throw new Error('Missing browser tab for request policy');
  const { tabId } = ExtensionParent.apiManager.global.tabTracker.getBrowserData(browser);
  if (!Number.isInteger(tabId) || tabId < 0) throw new Error('Missing request policy tab ID');

  const decisions = window.shanshuiManagement.requestDecisions ??= new Map();
  const pending = new Map();
  let sequence = 0;
  function finish(id, allow) {
    const entry = pending.get(id);
    if (!entry) return;
    pending.delete(id);
    window.clearTimeout(entry.timer);
    entry.resolve({ cancel: !allow });
  }
  function authorize(request) {
    if (!request.url.startsWith('http://') && !request.url.startsWith('https://')) return;
    return new Promise(resolve => {
      // A redirect is a new policy decision, even when Gecko reuses its network request ID.
      const id = String(++sequence);
      const timer = window.setTimeout(() => finish(id, false), 15000);
      pending.set(id, { resolve, timer });
      try {
        send(JSON.stringify({
          context, document: request.type === 'main_frame',
          request: { request: id, url: request.url, method: request.method }
        }));
      } catch {
        finish(id, false);
      }
    });
  }
  if (decisions.has(context)) throw new Error('Request policy is already attached');
  WebRequest.onBeforeRequest.addListener(authorize, { tabId }, ['blocking']);
  decisions.set(context, finish);
  function detach() {
    tab.removeEventListener('TabClose', detach);
    window.removeEventListener('unload', detach);
    for (const id of pending.keys()) finish(id, false);
    WebRequest.onBeforeRequest.removeListener(authorize);
    decisions.delete(context);
  }
  tab.addEventListener('TabClose', detach);
  window.addEventListener('unload', detach);
  return true;
}
