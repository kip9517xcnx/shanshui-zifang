import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { runInNewContext } from 'node:vm';

// Run the production window listener with Gecko's remote channel metadata.
// Remote requests have new wrapper identities for each progress notification.
const source = await readFile(new URL('../internal/mullvad/desktop/window.js', import.meta.url), 'utf8');
const start = source.indexOf('    function doc(t,');
const end = source.indexOf('    window.addEventListener(', start);
assert.ok(start >= 0 && end > start);
const WPL = {
  STATE_START: 1, STATE_STOP: 2, STATE_IS_NETWORK: 4,
  LOCATION_CHANGE_SAME_DOCUMENT: 8, LOCATION_CHANGE_ERROR_PAGE: 16
};
const ABORTED = 0x804b0002;
globalThis.JSWindowActorChild = class {};
const { ShanshuiPolicyChild } = await import('../internal/mullvad/desktop/ShanshuiPolicyChild.sys.mjs');
const actor = new ShanshuiPolicyChild();
actor.document = { readyState: 'complete', documentURI: 'https://fixture.example/' };
assert.equal(actor.receiveMessage({ name: 'Shanshui:DocumentState' }), 'complete');
assert.equal(actor.receiveMessage({ name: 'OtherMessage' }), undefined);

function fixture(initialURL = 'https://old.example/', standalone = true) {
  const events = [], updates = [];
  const browser = { currentURI: { spec: initialURL },
    browsingContext: {}, canGoBack: false, canGoForward: false };
  function document(url, title, readyState = 'complete') {
    return { documentURI: { spec: url }, documentTitle: title, readyState,
      getActor(name) {
        assert.equal(name, 'ShanshuiPolicy');
        return { sendQuery: async name => {
          assert.equal(name, 'Shanshui:DocumentState');
          return this.readyState;
        } };
      } };
  }
  browser.browsingContext.currentWindowGlobal = document(initialURL, 'Old page');
  const tab = { id: 'page', tab: {}, browser, guarded: true, nav: '', method: 'GET' };
  let listener;
  const sandbox = {
    forBrowser: new WeakMap([[browser, tab]]),
    standalone,
    socket: { readyState: 1 }, WebSocket: { OPEN: 1 },
    event(method, params) { events.push(structuredClone({ method, params })); },
    management() {}, isWeb: url => /^https?:\/\//i.test(url), serial: 0,
    Ci: { nsIWebProgressListener: WPL, nsIChannel: {}, nsIHttpChannel: {} },
    Cr: { NS_BINDING_ABORTED: ABORTED }, Components: { isSuccessCode: status => status === 0 },
    bar: { update(_, state) { updates.push(structuredClone(state)); } },
    gBrowser: { selectedTab: tab.tab, tabContainer: { addEventListener() {} },
      addTabsProgressListener(value) { listener = value; } }
  };
  runInNewContext(source.slice(start, end), sandbox);
  const progress = { isTopLevel: true };
  function request(url, originalURL = url) {
    return { QueryInterface(iface) {
      if (iface === sandbox.Ci.nsIHttpChannel) throw Error('remote progress channel has no HTTP response metadata');
      return { URI: { spec: url }, originalURI: { spec: originalURL } };
    } };
  }
  function state(url, flags, status = 0, originalURL = url) {
    return listener.onStateChange(browser, progress, request(url, originalURL), flags | WPL.STATE_IS_NETWORK, status);
  }
  function commit(url, title, originalURL = url, flags = 0, readyState = 'complete') {
    browser.currentURI.spec = url;
    if (flags & WPL.LOCATION_CHANGE_SAME_DOCUMENT) {
      const current = browser.browsingContext.currentWindowGlobal;
      current.documentURI.spec = url;
      current.documentTitle = title;
    } else browser.browsingContext.currentWindowGlobal = document(url, title, readyState);
    listener.onLocationChange(browser, progress, request(url, originalURL), { spec: url }, flags);
  }
  return { tab, browser, events, updates, state, commit };
}

const concurrent = fixture();
await concurrent.state('https://a.example/', WPL.STATE_START);
await concurrent.state('https://b.example/', WPL.STATE_START);
const pendingNav = concurrent.tab.nav;
const eventCount = concurrent.events.length, updateCount = concurrent.updates.length;
for (const status of [0, ABORTED]) {
  await concurrent.state('https://a.example/', WPL.STATE_STOP, status);
  assert.equal(concurrent.tab.loading, true, 'an earlier STOP keeps the current load active');
  assert.equal(concurrent.tab.nav, pendingNav);
  assert.equal(concurrent.events.length, eventCount, 'an earlier STOP cannot publish a current navigation load');
  assert.equal(concurrent.updates.length, updateCount, 'an earlier STOP cannot overwrite the address bar');
}
concurrent.commit('https://b.example/', 'Current page');
await concurrent.state('https://b.example/', WPL.STATE_STOP);
assert.equal(concurrent.tab.loading, false);
assert.deepEqual(concurrent.events.slice(-2).map(event => event.method), ['browsingContext.load', 'desktop.document']);
assert.equal(concurrent.events.at(-1).params.title, 'Current page');
const finishedEvents = concurrent.events.length, finishedUpdates = concurrent.updates.length;
await concurrent.state('https://b.example/', WPL.STATE_STOP);
assert.equal(concurrent.events.length, finishedEvents, 'repeated STOP does not finish a lifecycle twice');
assert.equal(concurrent.updates.length, finishedUpdates);

// A same-address reload has a fresh START even though the destination is unchanged.
await concurrent.state('https://b.example/', WPL.STATE_START);
assert.notEqual(concurrent.tab.nav, pendingNav);
concurrent.commit('https://b.example/', 'Reloaded page');
await concurrent.state('https://b.example/', WPL.STATE_STOP);
assert.equal(concurrent.tab.loading, false);
assert.equal(concurrent.events.at(-1).params.title, 'Reloaded page');

const redirected = fixture();
const entry = 'https://entry.example/saved', final = 'https://lookup.example/result';
await redirected.state(entry, WPL.STATE_START);
redirected.commit(final, 'IP lookup', entry);
await redirected.state(final, WPL.STATE_STOP, 0, entry);
assert.equal(redirected.tab.loading, false, 'the final redirect channel retains the original navigation URI');
assert.equal(redirected.events.at(-2).params.url, final);
assert.equal(redirected.events.at(-1).params.title, 'IP lookup');

const sameDocument = fixture();
await sameDocument.state(entry, WPL.STATE_START);
sameDocument.commit(entry, 'Entry page');
sameDocument.commit(entry + '#section', 'Entry page', entry, WPL.LOCATION_CHANGE_SAME_DOCUMENT);
assert.equal(sameDocument.events.at(-1).params.sameDocument, true);
await sameDocument.state(entry, WPL.STATE_STOP);
assert.equal(sameDocument.tab.loading, false);
assert.equal(sameDocument.events.at(-2).params.url, entry + '#section');
assert.equal(sameDocument.events.at(-1).params.title, 'Entry page');

const reload = fixture();
await reload.state(entry, WPL.STATE_START);
reload.commit(entry, 'Original page');
await reload.state(entry, WPL.STATE_START);
reload.commit(entry, 'Reloading page', entry, 0, 'loading');
const reloadEvents = reload.events.length, reloadUpdates = reload.updates.length;
for (const status of [0, ABORTED]) {
  await reload.state(entry, WPL.STATE_STOP, status);
  assert.equal(reload.tab.loading, true, 'old same-URL STOP cannot end the committed reload');
  assert.equal(reload.events.length, reloadEvents);
  assert.equal(reload.updates.length, reloadUpdates);
}
reload.browser.browsingContext.currentWindowGlobal.readyState = 'complete';
await reload.state(entry, WPL.STATE_STOP);
assert.equal(reload.tab.loading, false);
assert.equal(reload.events.at(-1).params.title, 'Reloading page');

// An actor query may resolve after another navigation or WindowGlobal replaces it.
for (const replace of ['navigation', 'document']) {
  const delayed = fixture();
  await delayed.state(entry, WPL.STATE_START);
  delayed.commit(entry, 'Querying page');
  const current = delayed.browser.browsingContext.currentWindowGlobal;
  let answer;
  current.getActor = () => ({ sendQuery: () => new Promise(resolve => { answer = resolve; }) });
  const stop = delayed.state(entry, WPL.STATE_STOP);
  if (replace === 'navigation') await delayed.state(entry, WPL.STATE_START);
  else delayed.commit(entry, 'Replacement document');
  const count = delayed.events.length;
  answer('complete');
  await stop;
  assert.equal(delayed.tab.loading, true, 'a stale actor reply cannot finish a newer load');
  assert.equal(delayed.events.length, count);
}

const lateHash = fixture();
await lateHash.state(entry, WPL.STATE_START);
lateHash.commit(entry, 'Current page');
let answerHash;
lateHash.browser.browsingContext.currentWindowGlobal.getActor = () => ({
  sendQuery: () => new Promise(resolve => { answerHash = resolve; })
});
const hashStop = lateHash.state(entry, WPL.STATE_STOP);
lateHash.commit(entry + '#current', 'Current page', entry, WPL.LOCATION_CHANGE_SAME_DOCUMENT);
answerHash('complete');
await hashStop;
assert.equal(lateHash.tab.loading, false, 'same-document URL changes keep the current completion valid');
assert.equal(lateHash.events.at(-2).params.url, entry + '#current');

for (const initialURL of ['about:blank', 'https://old.example/']) {
  for (const status of [0, ABORTED]) {
    const noContent = fixture(initialURL);
    await noContent.state(entry, WPL.STATE_START);
    await noContent.state(entry, WPL.STATE_STOP, status, entry);
    assert.equal(noContent.tab.loading, false);
    assert.deepEqual(noContent.events.at(-1), { method: 'desktop.navigationNoDocument', params: { context: 'page', navigation: noContent.tab.nav } });
    assert.equal(noContent.updates.at(-1).url, initialURL === 'about:blank' ? '' : initialURL, 'the address bar keeps the existing document');
  }
}
const embedded = fixture('about:blank', false);
await embedded.state(entry, WPL.STATE_START);
const beforeAbort = embedded.events.length;
await embedded.state(entry, WPL.STATE_STOP, ABORTED);
assert.equal(embedded.events.length, beforeAbort, 'the standalone event is private to the independent window');
const committedAbort = fixture();
await committedAbort.state(entry, WPL.STATE_START);
committedAbort.commit(entry, 'Committed page');
const beforeCommittedAbort = committedAbort.events.length;
await committedAbort.state(entry, WPL.STATE_STOP, ABORTED);
assert.equal(committedAbort.events.length, beforeCommittedAbort, 'aborting a committed document is not a no-document completion');

console.log('Gecko navigation lifecycle checks passed.');
