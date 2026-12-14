const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const html = fs.readFileSync(path.join(__dirname, 'index.html'), 'utf8');
const script = html.match(/<script>\s*([\s\S]*?)<\/script>/)[1].replace(/\nload\(\);\s*$/, '');

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

function pageHarness() {
  const elements = new Map();
  const listeners = new Map();
  const document = {
    activeElement: null,
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, new Element(id));
      return elements.get(id);
    },
    createElement(tag) { return new Element(tag); },
    createElementNS(_namespace, tag) { return new Element(tag); },
    createTextNode(text) { return { textContent: text }; },
    querySelector() { return this.getElementById('issue-scroll'); },
    addEventListener(type, callback) { listeners.set(type, callback); },
  };
  class Element {
    constructor(id) {
      this.id = id;
      this.children = [];
      this.listeners = new Map();
      this.attributes = {};
      this.style = {};
      this.dataset = {};
      this.hidden = false;
      this.textContent = id === 'boot' ? JSON.stringify({ config_path: 'test.toml' }) : '';
      this.value = id === 'issue-set' ? 'open' : 'all';
      this.classList = { add() {}, remove() {}, toggle() {} };
    }
    replaceChildren(...children) { this.children = children; }
    append(...children) { this.children.push(...children); }
    appendChild(child) { this.children.push(child); }
    addEventListener(type, callback) { this.listeners.set(type, callback); }
    setAttribute(name, value) { this.attributes[name] = value; }
    focus() { document.activeElement = this; }
    getBoundingClientRect() { return { left: 0, top: 0, width: 10, height: 10 }; }
  }
  document.body = new Element('body');
  const context = vm.createContext({
    document,
    window: { innerWidth: 800, innerHeight: 600 },
    URLSearchParams,
    fetch: async () => { throw new Error('fetch not configured'); },
  });
  vm.runInContext(script, context);
  return { context, document, listeners, element: (id) => document.getElementById(id) };
}

test('body read failures show a recoverable error', async () => {
  const page = pageHarness();
  page.context.fetch = async () => ({ ok: false, text: async () => { throw new Error('read failed'); } });
  await assert.doesNotReject(page.context.load(false));
  assert.equal(page.element('pending').hidden, false);
  assert.match(page.element('pending').textContent, /Could not load issue stats/);

  page.context.fetch = async () => ({ ok: true, json: async () => { throw new Error('invalid JSON'); } });
  await assert.doesNotReject(page.context.load(false));
  assert.match(page.element('pending').textContent, /Could not load issue stats/);
});

test('a stale error body cannot replace a newer selection', async () => {
  const page = pageHarness();
  const oldBody = deferred();
  const oldBodyStarted = deferred();
  let requests = 0;
  page.context.fetch = async () => {
    requests++;
    return requests === 1
      ? { ok: false, text: () => { oldBodyStarted.resolve(); return oldBody.promise; } }
      : { ok: true, json: async () => ({ initialized: false, repo: 'all', repos: [], repos_needing_init: ['owner/a'] }) };
  };
  const oldLoad = page.context.load(false);
  await oldBodyStarted.promise;
  const newLoad = page.context.load(false);
  await newLoad;
  const newestText = page.element('pending').textContent;
  oldBody.resolve('stale server error');
  await oldLoad;
  assert.equal(page.element('pending').textContent, newestText);
});

test('severity changes keep the selected filter on an error', async () => {
  const page = pageHarness();
  const severity = page.element('severity');
  severity.value = 'major';
  let requests = 0;
  page.context.fetch = async () => { requests++; return { ok: false, text: async () => 'bad request' }; };
  await severity.listeners.get('change')({ type: 'change' });
  assert.equal(severity.value, 'major');
  assert.equal(requests, 1);
});

test('repo changes preserve severity and show HTTP 500 errors', async () => {
  const page = pageHarness();
  page.element('repo').value = 'owner/a';
  page.element('severity').value = 'major';
  let requests = 0;
  page.context.fetch = async () => {
    requests++;
    return { ok: false, status: 500, text: async () => 'database unavailable' };
  };
  await page.context.load(true);
  assert.equal(page.element('severity').value, 'major');
  assert.equal(page.element('pending').textContent, 'database unavailable');
  assert.equal(requests, 1);
});

test('repo changes retry all severities only for an invalid-severity 400', async () => {
  const page = pageHarness();
  page.element('repo').value = 'owner/a';
  page.element('severity').value = 'major';
  let requests = 0;
  page.context.fetch = async () => {
    requests++;
    return requests === 1
      ? { ok: false, status: 400, text: async () => 'unknown severity "major"' }
      : { ok: true, json: async () => ({ initialized: false, repo: 'owner/a', repos: [], repos_needing_init: ['owner/a'] }) };
  };
  await page.context.load(true);
  assert.equal(page.element('severity').value, 'all');
  assert.equal(requests, 2);
});

test('drawer moves focus in on open and back to its component on close', () => {
  const page = pageHarness();
  assert.ok(/id="issue-panel"[^>]*role="dialog"[^>]*aria-labelledby="issue-name"/.test(html), 'drawer needs an accessible dialog label');
  const summary = {
    initialized: true, severity_open: [], issues: [],
    components: [{ component: 'sql', open: 1, new: 0, fixed: 0,
      open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} }],
  };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderTable(summary);
  const button = page.element('components').children[0].children[0].children[1];
  button.listeners.get('click')();
  assert.equal(page.document.activeElement, page.element('issue-close'));
  assert.equal(page.element('issue-panel').hidden, false);
  page.element('issue-close').listeners.get('click')();
  const restored = page.element('components').children[0].children[0].children[1];
  assert.equal(page.document.activeElement, restored);
  restored.listeners.get('click')();
  page.listeners.get('keydown')({ key: 'Escape' });
  assert.equal(page.document.activeElement, page.element('components').children[0].children[0].children[1]);
});

test('severity legend samples use the plotted line dash patterns', () => {
  const page = pageHarness();
  const summary = {
    severity: 'all',
    severity_open: ['minor', 'major', 'critical'].map((severity) => ({ severity, open: 1 })),
    severity_weeks: [
      { week_start: '2026-12-04', open_by_severity: { minor: 1, major: 1, critical: 1 }, without_severity: 0 },
      { week_start: '2026-12-11', open_by_severity: { minor: 1, major: 1, critical: 1 }, without_severity: 0 },
    ],
  };
  page.context.renderSeverity(summary);
  const keys = page.element('severity-key').children;
  const chartLines = page.element('severity-chart').children[0].children
    .filter((node) => node.id === 'line' && node.attributes['pointer-events'] === 'none');
  assert.equal(keys.length, 3);
  for (let index = 0; index < keys.length; index++) {
    const mark = keys[index].children[0];
    assert.equal(mark.id, 'svg');
    assert.equal(mark.children[0].attributes['stroke-dasharray'] || '', chartLines[index].attributes['stroke-dasharray'] || '');
  }
});

test('visible components keep distinct colors across chart, key, table, and reorder', () => {
  const page = pageHarness();
  const names = ['planner', 'tikv', 'sql', 'storage', 'executor', 'ddl', 'pd', 'backup', 'import', 'query', 'optimizer', 'server'];
  const colors = names.map((name) => page.context.componentColor(name));
  assert.equal(new Set(colors).size, names.length, 'visible component colors must not collide');
  assert.notEqual(page.context.componentColor(''), page.context.componentColor('Other'), 'neutral groups should remain distinct');
  const rows = ['planner', 'tikv'].map((component) => ({
    component, open: 1, new: 1, fixed: 0,
    open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {},
  }));
  const summary = {
    severity_open: [], components: rows,
    weeks: [{ week_start: '2026-12-11', new_total: 2, fixed_total: 0,
      new_by_primary_component: { planner: 1, tikv: 1 }, fixed_by_primary_component: {} }],
  };
  function readColors() {
    page.context.renderTable(summary);
    page.context.renderMovement(summary);
    const table = Object.fromEntries(page.element('components').children.map((tr) => [
      tr.children[0].children[1].textContent, tr.children[0].children[0].style.background,
    ]));
    const key = Object.fromEntries(page.element('component-key').children.map((item) => [
      item.children[1].textContent, item.children[0].style.background,
    ]));
    const bars = Object.fromEntries(page.element('new-chart').children[0].children
      .filter((node) => node.id === 'rect')
      .map((node) => [node.attributes['aria-label'].split(' ')[2], node.attributes.fill]));
    return { table, key, bars };
  }
  const before = readColors();
  assert.notEqual(before.table.planner, before.table.tikv);
  for (const name of ['planner', 'tikv']) {
    assert.equal(before.table[name], before.key[name]);
    assert.equal(before.table[name], before.bars[name]);
  }
  summary.components.reverse();
  const after = readColors();
  for (const name of ['planner', 'tikv']) {
    assert.equal(after.table[name], before.table[name]);
    assert.equal(after.key[name], before.key[name]);
    assert.equal(after.bars[name], before.bars[name]);
  }
});

test('distinct Other-suffix components keep separate neutral colors and labels', () => {
  const page = pageHarness();
  const names = ['component/other', 'sig/other'];
  assert.notEqual(page.context.componentColor(names[0]), page.context.componentColor(names[1]));
  assert.notEqual(page.context.componentColor(names[0]), page.context.componentColor(''));
  const summary = {
    severity_open: [],
    components: names.map((component) => ({ component, open: 1, new: 1, fixed: 0,
      open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} })),
    weeks: [{ week_start: '2026-12-11', new_total: 2, fixed_total: 0,
      new_by_primary_component: { 'component/other': 1, 'sig/other': 1 }, fixed_by_primary_component: {} }],
  };
  function readColors() {
    page.context.renderTable(summary);
    page.context.renderMovement(summary);
    const table = Object.fromEntries(page.element('components').children.map((tr) => [
      tr.children[0].children[1].textContent, tr.children[0].children[0].style.background,
    ]));
    const key = Object.fromEntries(page.element('component-key').children.map((item) => [
      item.children[1].textContent, item.children[0].style.background,
    ]));
    const bars = Object.fromEntries(page.element('new-chart').children[0].children
      .filter((node) => node.id === 'rect')
      .map((node) => [node.attributes['aria-label'].split(' ')[2], node.attributes.fill]));
    return { table, key, bars };
  }
  const before = readColors();
  for (const name of names) {
    assert.equal(before.table[name], page.context.componentColor(name));
    assert.equal(before.key[name], before.table[name]);
    assert.equal(before.bars[name], before.table[name]);
  }
  summary.components.reverse();
  const after = readColors();
  for (const name of names) assert.equal(after.table[name], before.table[name]);
});
