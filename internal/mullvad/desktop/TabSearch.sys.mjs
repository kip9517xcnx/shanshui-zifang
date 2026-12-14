// The picker belongs to this browser.xhtml only. Drop the query and all
// results when hidden, including on a switch to another profile's window.
export function createTabSearch(win, { element, button, orderedTabs, activeID, iconFor, activate, canOpen }) {
  const trigger = button('', toggle);
  trigger.className = 'tab-search-toggle';
  trigger.title = '搜索标签页 (Ctrl+Shift+A)';
  trigger.setAttribute('aria-label', '搜索标签页');
  trigger.setAttribute('aria-haspopup', 'dialog');
  trigger.setAttribute('aria-expanded', 'false');
  trigger.hidden = true;
  trigger.addEventListener('mousedown', event => {
    if (event.isTrusted && event.button === 0) event.preventDefault();
  });
  const panel = element('div');
  panel.className = 'tab-menu tab-search';
  panel.hidden = true;
  panel.setAttribute('role', 'dialog');
  panel.setAttribute('aria-label', '查找已打开的标签页');
  const field = element('div');
  field.className = 'tab-search-field';
  const search = element('input');
  search.type = 'search';
  search.autocomplete = 'off';
  search.spellcheck = false;
  search.placeholder = '搜索标题或域名';
  search.setAttribute('aria-label', search.placeholder);
  search.setAttribute('role', 'combobox');
  search.setAttribute('aria-autocomplete', 'list');
  search.setAttribute('aria-expanded', 'true');
  const count = element('span');
  count.setAttribute('role', 'status');
  field.append(search, count);
  const results = element('div');
  results.id = 'tab-matches';
  results.setAttribute('role', 'listbox');
  results.setAttribute('aria-label', '已打开的标签页');
  search.setAttribute('aria-controls', results.id);
  const empty = element('div', '没有匹配的标签页');
  empty.className = 'tab-search-empty';
  panel.append(field, results, empty);
  let restore = null, highlighted = null;
  const entries = new Map();

  function close(returnFocus = false) {
    if (panel.hidden) return;
    panel.hidden = true;
    panel.removeAttribute('data-open');
    trigger.setAttribute('aria-expanded', 'false');
    search.value = '';
    search.removeAttribute('aria-activedescendant');
    entries.clear();
    highlighted = null;
    results.replaceChildren();
    if (returnFocus) restore?.focus({ preventScroll: true });
    restore = null;
  }
  function toggle() {
    if (!panel.hidden) { close(true); return; }
    if (!canOpen() || !orderedTabs().length) return;
    restore = win.document.activeElement || win.gBrowser.selectedBrowser;
    while (restore.shadowRoot?.activeElement) restore = restore.shadowRoot.activeElement;
    panel.hidden = false;
    trigger.setAttribute('aria-expanded', 'true');
    panel.setAttribute('data-open', 'true');
    refresh();
    search.focus({ preventScroll: true });
  }
  function highlight(row) {
    if (highlighted === row) return;
    highlighted?.setAttribute('aria-selected', 'false');
    highlighted = row;
    if (!row) { search.removeAttribute('aria-activedescendant'); return; }
    row.setAttribute('aria-selected', 'true');
    search.setAttribute('aria-activedescendant', row.id);
    row.scrollIntoView({ block: 'nearest', behavior: 'instant' });
  }
  function choose(row) {
    if (!row || panel.hidden || !canOpen() || row.hidden || entries.get(row.dataset.id)?.row !== row) return;
    close(true);
    activate(row.dataset.id);
  }
  function filter() {
    const words = search.value.trim().toLowerCase().split(/\s+/);
    let first, current, matches = 0;
    for (const { row, text } of entries.values()) {
      row.hidden = !words.every(word => text.includes(word));
      if (row.hidden) continue;
      first ??= row;
      if (row.dataset.id === activeID()) current = row;
      matches++;
    }
    count.textContent = matches + ' 个标签';
    empty.hidden = matches !== 0;
    if (!highlighted || highlighted.hidden || !entries.has(highlighted.dataset.id)) {
      highlight(current || first);
    }
  }
  function refresh() {
    if (panel.hidden) return;
    const tabs = orderedTabs();
    if (!tabs.length || !canOpen()) { close(); return; }
    // Reuse unchanged rows while page titles and progress update. Rebuilding
    // the list on every notification loses pointer targets and scroll position.
    const old = new Map(entries);
    entries.clear();
    let cursor = results.firstElementChild;
    for (const tab of tabs) {
      let entry = old.get(tab.id);
      if (!entry) {
        const row = element('div');
        row.setAttribute('role', 'option');
        row.setAttribute('aria-selected', 'false');
        row.dataset.id = tab.id;
        row.id = 'match-' + tab.id;
        const title = element('span'), host = element('small');
        const label = element('div');
        label.append(title, host);
        row.append(label);
        row.addEventListener('mousedown', event => { if (event.isTrusted) event.preventDefault(); });
        row.addEventListener('click', event => { if (event.isTrusted) choose(row); });
        entry = { row, title, host };
      }
      const { row, title, host } = entry;
      if (!entry.icon || entry.favicon !== tab.favicon) {
        entry.icon?.remove();
        entry.icon = iconFor(tab.id);
        entry.favicon = tab.favicon;
        row.insertBefore(entry.icon, row.firstElementChild);
      }
      const name = tab.title || '新标签页';
      if (title.textContent !== name) title.textContent = name;
      let domain = '';
      if (tab.url) {
        try { domain = new win.URL(tab.url).host; } catch { /* An empty tab has no domain. */ }
      }
      if (host.textContent !== domain) host.textContent = domain;
      entry.text = (name + ' ' + host.textContent).toLowerCase();
      row.toggleAttribute('data-current', tab.id === activeID());
      if (row !== cursor) results.insertBefore(row, cursor);
      cursor = row.nextElementSibling;
      entries.set(tab.id, entry);
      old.delete(tab.id);
    }
    for (const { row } of old.values()) row.remove();
    filter();
  }
  search.addEventListener('input', event => {
    if (!event.isTrusted) return;
    filter();
    highlighted?.scrollIntoView({ block: 'nearest', behavior: 'instant' });
  });
  search.addEventListener('keydown', event => {
    if (!event.isTrusted || event.isComposing || event.keyCode === 229 || panel.hidden) return;
    if (event.key === 'Escape') close(true);
    else if (event.key === 'Enter') {
      if (!event.repeat) choose(highlighted);
    } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      const rows = [...results.children].filter(row => !row.hidden);
      const step = event.key === 'ArrowDown' ? 1 : -1;
      if (rows.length) highlight(rows[(rows.indexOf(highlighted) + step + rows.length) % rows.length]);
    } else return;
    event.preventDefault();
    event.stopPropagation();
  });
  search.addEventListener('blur', () => close());
  function outside(event) {
    if (!panel.hidden && !event.composedPath().includes(panel) && !event.composedPath().includes(trigger)) close();
  }
  return { trigger, panel, toggle, close, refresh, outside };
}
