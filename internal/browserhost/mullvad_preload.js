(send) => {
  const emit = (message) => send(JSON.stringify(message));
  let last = '';
  const report = () => {
    const current = JSON.stringify({type: 'document', title: document.title, url: location.href});
    if (current !== last) { last = current; send(current); }
  };
  addEventListener('DOMContentLoaded', () => {
    report();
    new MutationObserver(report).observe(document.head || document.documentElement, {childList: true, subtree: true, characterData: true});
  }, {once: true});
  addEventListener('popstate', report);
  addEventListener('hashchange', report);

  const popup = (target) => {
    const url = new URL(target || 'about:blank', location.href).href;
    emit({type: 'popup', url, userInitiated: navigator.userActivation.isActive});
    return null;
  };
  Object.defineProperty(window, 'open', {value: popup, configurable: true, writable: true});
  addEventListener('click', (event) => {
    const link = event.target.closest?.('a[href]');
    if (!event.isTrusted || !link || (link.target !== '_blank' && !event.ctrlKey && !event.metaKey)) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    popup(link.href);
  }, true);
  addEventListener('auxclick', (event) => {
    const link = event.target.closest?.('a[href]');
    if (!event.isTrusted || event.button !== 1 || !link) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    popup(link.href);
  }, true);
  addEventListener('contextmenu', (event) => {
    if (!event.isTrusted) return;
    const link = event.target.closest?.('a[href]');
    const source = event.target.currentSrc || event.target.src;
    emit({type: 'save-grant', urls: [link?.href, source].filter(Boolean)});
  }, true);
}
