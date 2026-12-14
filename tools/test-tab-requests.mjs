import assert from 'node:assert/strict';

// Exercise the shipped listener with the same channel metadata Gecko supplies.
let authorize;
globalThis.ChromeUtils = { importESModule: () => ({ WebRequest: { onBeforeRequest: {
  addListener(listener) { authorize = listener; },
  removeListener() {}
} } }) };
const { watchTabRequests } = await import('../internal/mullvad/desktop/TabRequests.sys.mjs');
const blocked = [], sent = [];
const watcher = watchTabRequests({ tabs: new Map([[7, { id: 'managed', guarded: true }]]), win: globalThis,
  block: kind => blocked.push(kind), send: event => sent.push(event) });
const target = 'https://fixture.test/resource';
for (const metadata of [
  { originUrl: 'https://fixture.test/worker.js' },
  { documentUrl: 'https://fixture.test/page' },
  { originUrl: 'moz-extension://test/background', documentUrl: 'https://fixture.test/' },
  {}, { originUrl: 'about:blank' }
]) {
  assert.deepEqual(authorize({ tabId: -1, url: target, ...metadata }), { cancel: true });
}
assert.equal(blocked.length, 5);
assert.equal(authorize({ tabId: -1, url: target, originUrl: 'moz-extension://test/background.html' }), undefined);
assert.equal(authorize({ tabId: -1, url: target, originUrl: 'chrome://browser/content/browser.xhtml' }), undefined);
assert.deepEqual(authorize({ tabId: 8, url: target }), { cancel: true });
const decision = authorize({ tabId: 7, url: target, method: 'GET', type: 'script' });
assert.equal(sent.length, 1);
watcher.decide({ context: 'managed', request: sent[0].request.request, allow: true });
assert.deepEqual(await decision, { cancel: false });
watcher.close();
console.log('Gecko request attribution checks passed.');
