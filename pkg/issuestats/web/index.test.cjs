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

function pageHarness(initialURL = 'http://example.test/') {
  const elements = new Map();
  const listeners = new Map();
  const windowListeners = new Map();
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
      this.textContent = '';
      this.value = id === 'issue-set' ? 'open' : id === 'week' ? 'current' : 'all';
      this.classList = { add() {}, remove() {}, toggle() {} };
    }
    replaceChildren(...children) { this.children = children; }
    append(...children) { this.children.push(...children); }
    appendChild(child) { this.children.push(child); }
    addEventListener(type, callback) { this.listeners.set(type, callback); }
    setAttribute(name, value) { this.attributes[name] = value; }
    focus() { document.activeElement = this; }
    querySelectorAll() { return this.focusable || []; }
    getBoundingClientRect() { return { left: 0, top: 0, width: 10, height: 10 }; }
  }
  document.body = new Element('body');
  const window = {
    location: new URL(initialURL),
    setTimeout(callback, delay) { this.reload = callback; this.delay = delay; },
    innerWidth: 800, innerHeight: 600,
    addEventListener(type, callback) { windowListeners.set(type, callback); },
  };
  window.history = {
    calls: [],
    pushState(_state, _title, url) { this.calls.push(['push', url]); window.location = new URL(url, window.location.href); },
    replaceState(_state, _title, url) { this.calls.push(['replace', url]); window.location = new URL(url, window.location.href); },
  };
  const context = vm.createContext({
    document,
    window,
    URL, URLSearchParams,
    fetch: async () => { throw new Error('fetch not configured'); },
  });
  vm.runInContext(script, context);
  return { context, document, listeners, windowListeners, element: (id) => document.getElementById(id) };
}

test('header shows init and sync times for the selected repos', () => {
  const page = pageHarness();
  const repos = [
    { name: 'owner/a', initialized: true, initialized_at: '2026-12-17T08:59:14Z', last_sync_at: '2026-12-17T10:21:27Z' },
    { name: 'owner/b', initialized: false, initialized_at: null, last_sync_at: null },
  ];
  const status = page.element('sync-status');

  page.context.renderSyncStatus({ repo: 'all', repos });
  assert.equal(status.hidden, false);
  assert.equal(status.children.length, 2);
  assert.match(status.children[0].textContent, /owner\/a.*Initialized .*Last sync /);
  assert.match(status.children[1].textContent, /owner\/b.*Not initialized/);

  page.context.renderSyncStatus({ repo: 'owner/a', repos });
  assert.equal(status.children.length, 1);
  assert.match(status.children[0].textContent, /owner\/a.*Last sync /);

  page.context.renderSyncStatus({ repo: 'all', repos: [] });
  assert.equal(status.hidden, true);
});

test('empty dashboard explains setup and refreshes while waiting for the first scan', async () => {
  const page = pageHarness();
  let needsToken = true;
  page.context.fetch = async () => ({ ok: true, json: async () => ({
    initialized: false, repos: [], repo: 'all', repos_needing_init: ['owner/a'], github_token_required: needsToken,
  }) });
  await page.context.load(false);
  assert.match(page.element('pending').textContent, /PUT \/api\/github-token/);
  assert.equal(page.context.window.location.searchParams.get('week'), 'current');
  assert.equal(page.context.window.location.searchParams.get('repo'), 'all');
  assert.equal(page.context.window.location.searchParams.get('severity'), 'all');
  assert.equal(page.context.window.delay, 15000);
  needsToken = false;
  page.element('severity-filter').open = true;
  page.context.window.reload();
  await new Promise(setImmediate);
  assert.match(page.element('pending').textContent, /Sync paused/);
  page.element('severity-filter').open = false;
  page.context.window.reload();
  await new Promise(setImmediate);
  assert.match(page.element('pending').textContent, /first sync of owner\/a/);
});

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
  page.element('components').children[0].listeners.get('click')({ target: button });
  assert.equal(page.document.activeElement, page.element('issue-close'));
  assert.equal(page.element('issue-panel').hidden, false);
  page.element('issue-close').listeners.get('click')();
  const restored = page.element('components').children[0].children[0].children[1];
  assert.equal(page.document.activeElement, restored);
  page.element('components').children[0].listeners.get('click')({ target: restored });
  page.listeners.get('keydown')({ key: 'Escape' });
  assert.equal(page.document.activeElement, page.element('components').children[0].children[0].children[1]);
});

test('clicking a component row outside its name opens the issue drawer', () => {
  const page = pageHarness();
  const summary = {
    initialized: true, severity_open: [], issues: [],
    components: [{ component: 'sig/sql-infra', open: 1, new: 0, fixed: 0,
      open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} }],
  };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderTable(summary);
  const row = page.element('components').children[0];
  assert.equal(row.children[1].textContent, '1', 'click target is the count cell');
  row.listeners.get('click')({ target: row.children[1] });
  assert.equal(page.element('issue-panel').hidden, false);
  assert.equal(page.element('issue-name').textContent, 'sql-infra');
  assert.equal(page.document.activeElement, page.element('issue-close'));
});

test('issue drawer shows each issue severity beneath its title', () => {
  const page = pageHarness();
  const summary = {
    initialized: true, severity_open: [],
    components: [{ component: 'component/import', open: 2, new: 2, fixed: 0,
      open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} }],
    issues: [
      { number: 74783, title: 'Major import bug', url: 'https://example.test/74783',
        severity: 'severity/major', components: ['component/import'], new: true },
      { number: 74713, title: 'Unlabeled import bug', url: 'https://example.test/74713',
        severity: '', components: ['component/import'], new: true },
    ],
  };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.element('issue-set').value = 'new';
  page.context.renderTable(summary);
  page.element('components').children[0].listeners.get('click')({});
  const rows = page.element('issues').children;
  assert.equal(rows[0].children[1].children[1].textContent, 'major');
  assert.equal(rows[1].children[1].children[1].textContent, 'No severity');
  assert.equal(rows[0].children.length, 2, 'severity stays within the title column');
});

function ownerDrawer(issues, set = 'open') {
  const page = pageHarness();
  const summary = { initialized: true, severity_open: [], issues,
    components: [{ component: 'sql', open: 1, new: 1, fixed: 1,
      open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} }] };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.element('issue-set').value = set;
  page.context.renderTable(summary);
  page.element('components').children[0].listeners.get('click')({});
  return { page, rows: page.element('issues').children };
}

function ownerIssue(owners = {}) {
  return { number: 1, title: 'Bug', url: 'https://github.com/example/repo/issues/1',
    severity: 'major', components: ['sql'], open: true, new: true, fixed: true,
    assignees: [], pr_authors: [], ...owners };
}

function combinedTextContent(node) {
  return node.textContent + (node.children || []).map(combinedTextContent).join('');
}

test('drawer keeps assignees when linked PR authors are the same people', () => {
  const { rows } = ownerDrawer([ownerIssue({
    assignees: [{ login: 'alice', avatar_url: 'https://avatars.githubusercontent.com/u/1' },
      { login: 'bob', avatar_url: 'https://avatars.githubusercontent.com/u/2' }],
    pr_authors: [{ login: 'BOB', avatar_url: '' }, { login: 'ALICE', avatar_url: '' }],
  })]);
  const title = rows[0].children[1];
  assert.equal(title.children[1].textContent, 'major');
  const owner = title.children[2];
  const people = owner.children.filter((person) => person.children);
  assert.match(owner.textContent, /Assigned/);
  assert.deepEqual(people.map((person) => person.children[0].children[1].textContent), ['@alice', '@bob']);
  assert.equal(combinedTextContent(owner), 'Assigned: @alice, @bob');
  assert.equal(people[0].children[0].href, 'https://github.com/alice');
  assert.equal(people[0].children[0].children[0].src, 'https://avatars.githubusercontent.com/u/1');
  assert.equal(people[0].children[0].children[0].alt, 'alice avatar');
  assert.equal(people[1].children[0].children[0].alt, 'bob avatar');
  assert.equal(rows[0].children.length, 2);
});

test('drawer and owner filter prefer a divergent linked PR author', () => {
  const issue = ownerIssue({ number: 74532, assignees: [{ login: 'GMHDBJD' }],
    pr_authors: [{ login: 'siddontang' }] });
  const { rows } = ownerDrawer([issue]);
  assert.equal(combinedTextContent(rows[0].children[1].children[2]), 'PR author via linked PR: @siddontang');

  const page = pageHarness();
  const summary = { initialized: true, severity_open: [], components: [], issues: [issue],
    ownership: { github_assigned: 0, pr_author_fallback: 1, no_owner: 0,
      top_owners: [{ login: 'siddontang', count: 1 }] } };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderOwnership(summary);
  page.element('ownership-owners').children[0].listeners.get('click')();
  assert.equal(page.element('issue-count').textContent, '1');
  assert.equal(page.element('issue-name').textContent, '@siddontang');
});

test('drawer shows PR author fallback, unassigned, and unknown assignment distinctly', () => {
  const { rows } = ownerDrawer([
    ownerIssue({ pr_authors: [{ login: 'reviewer', avatar_url: 'https://avatars.githubusercontent.com/u/3' }] }),
    ownerIssue(),
    ownerIssue({ assignees: null, pr_authors: [] }),
    ownerIssue({ assignees: [], pr_authors: null }),
  ]);
  assert.match(rows[0].children[1].children[2].textContent, /PR author.*via linked PR/);
  assert.equal(combinedTextContent(rows[0].children[1].children[2]), 'PR author via linked PR: @reviewer');
  assert.equal(rows[0].children[1].children[2].children[0].children[0].children[1].textContent, '@reviewer');
  assert.equal(rows[1].children[1].children[2].textContent, 'Unassigned');
  assert.equal(rows[2].children[1].children[2].textContent, 'Assignment not synced');
  assert.equal(rows[3].children[1].children[2].textContent, 'Assignment not synced');
});

test('New and Fixed drawer views preserve null versus known-empty ownership', () => {
  for (const set of ['new', 'fixed']) {
    const { rows } = ownerDrawer([ownerIssue({ assignees: null, pr_authors: [] }), ownerIssue()], set);
    assert.equal(rows[0].children[1].children[2].textContent, 'Assignment not synced');
    assert.equal(rows[1].children[1].children[2].textContent, 'Unassigned');
  }
});

test('owner names stay text and unsafe profile/avatar URLs are discarded', () => {
  const { rows } = ownerDrawer([ownerIssue({ assignees: [
    { login: 'bad/name<script>', avatar_url: 'https://avatars.githubusercontent.com.evil.test/u/1' },
    { login: 'safe-name', avatar_url: 'javascript:alert(1)' },
  ] })]);
  const line = rows[0].children[1].children[2];
  const people = line.children.filter((node) => node.children);
  assert.equal(combinedTextContent(line), 'Assigned: @bad/name<script>, @safe-name');
  assert.equal(people[0].children[0].id, 'span');
  assert.equal(people[0].children[0].children[1].textContent, '@bad/name<script>');
  assert.equal(people[0].children[0].children[0].className, 'owner-avatar-fallback');
  assert.equal(people[1].children[0].href, 'https://github.com/safe-name');
  assert.equal(people[1].children[0].children[0].className, 'owner-avatar-fallback');
});

test('a failed GitHub avatar falls back to initials inside the profile link', () => {
  const page = pageHarness();
  const person = page.context.ownerPerson({ login: 'alice', avatar_url: 'https://avatars.githubusercontent.com/u/1' });
  const link = person.children[0];
  link.children[0].listeners.get('error')();
  assert.equal(link.href, 'https://github.com/alice');
  assert.equal(link.children[0].className, 'owner-avatar-fallback');
  assert.equal(link.children[0].dataset.initial, 'A');
  assert.equal(link.children[1].textContent, '@alice');
});

test('ownership panel shows filtered counts and at most ten top owners', () => {
  const page = pageHarness();
  page.context.renderOwnership({ repo: 'all', severity: 'major', ownership: {
    github_assigned: 4, pr_author_fallback: 2, no_owner: 1,
    top_owners: Array.from({ length: 11 }, (_, n) => ({ login: `owner${n}`, count: 11 - n,
      avatar_url: n === 0 ? 'https://avatars.githubusercontent.com/u/1' : '' })),
  } });
  assert.deepEqual(page.element('ownership-counts').children.map((node) => node.children[0].textContent), ['4', '2', '1']);
  assert.equal(page.element('ownership-owners').children.length, 10);
  assert.equal(page.element('ownership-owners').children[0].children[0].children[0].children[1].textContent, '@owner0');
  assert.equal(page.element('ownership-owners').children[0].children[1].textContent, '11');
  assert.match(page.element('ownership-note').textContent, /overlap/i);
  assert.match(html, /<\/div>\s*<section[^>]*id="ownership-panel"[\s\S]*?<h2>Components<\/h2>/);
});

test('clicking an owner shows only their open issues and returns focus on close', () => {
  const page = pageHarness();
  const summary = { initialized: true, severity_open: [], components: [],
    ownership: { github_assigned: 1, pr_author_fallback: 1, no_owner: 0,
      top_owners: [{ login: 'Alice', count: 2, avatar_url: '' }] },
    issues: [
      ownerIssue({ number: 1, assignees: [{ login: 'Alice' }], open: true }),
      ownerIssue({ number: 2, pr_authors: [{ login: 'alice' }], open: true }),
      ownerIssue({ number: 3, assignees: [{ login: 'Bob' }], open: true }),
      ownerIssue({ number: 4, assignees: [{ login: 'Alice' }], open: false }),
    ] };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderOwnership(summary);
  const button = page.element('ownership-owners').children[0];
  button.listeners.get('click')();
  assert.equal(page.element('issue-panel').hidden, false);
  assert.equal(page.element('issue-name').textContent, '@Alice');
  assert.equal(page.element('issue-count').textContent, '2');
  assert.equal(page.element('issues').children.length, 2);
  assert.equal(page.element('issue-set-control').hidden, true);
  page.element('issue-close').listeners.get('click')();
  assert.equal(page.element('issue-panel').hidden, true);
  assert.equal(page.document.activeElement, button);
});

test('severity choices combine named values while All clears them', () => {
  const page = pageHarness();
  const requests = [];
  page.context.fetch = async (url) => {
    requests.push(new URL(url, 'http://localhost').searchParams.get('severity'));
    return { ok: false, status: 500, text: async () => 'test' };
  };
  page.context.fillSeverities(['minor', 'major', 'critical'], []);
  const options = () => page.element('severity-options').children;
  options()[2].listeners.get('click')();
  options()[3].listeners.get('click')();
  assert.deepEqual(JSON.parse(page.element('severity').value), ['major', 'critical']);
  assert.equal(page.element('severity').textContent, 'major, critical');
  assert.deepEqual(JSON.parse(requests.at(-1)), ['major', 'critical']);
  options()[0].listeners.get('click')();
  assert.equal(page.element('severity').value, 'all');
  assert.equal(requests.at(-1), 'all');
  assert.equal(options()[0].attributes['aria-pressed'], 'true');
});

test('ownership panel distinguishes unavailable from known empty', () => {
  const page = pageHarness();
  page.context.renderOwnership({ ownership: null });
  assert.deepEqual(page.element('ownership-counts').children.map((node) => node.children[0].textContent), ['—', '—', '—']);
  assert.match(page.element('ownership-note').textContent, /current-week sync/i);
  assert.equal(page.element('ownership-owners').children.length, 0);
  page.context.renderOwnership({ ownership: { github_assigned: 0, pr_author_fallback: 0,
    no_owner: 0, top_owners: [] } });
  assert.deepEqual(page.element('ownership-counts').children.map((node) => node.children[0].textContent), ['0', '0', '0']);
  assert.match(page.element('ownership-empty').textContent, /No owners/i);
  assert.equal(page.element('ownership-empty').hidden, false);
});

test('ownership panel constrains long content at mobile widths', () => {
  assert.match(html, /<meta name="viewport" content="width=device-width, initial-scale=1">/);
  assert.match(html, /\.ownership-counts,\s*\.ownership-owners\s*\{[^}]*flex-wrap:\s*wrap/);
  assert.match(html, /\.ownership-row\s*\{[^}]*min-width:\s*0/);
  assert.match(html, /\.owner-person\s*\{[^}]*min-width:\s*0/);
  assert.match(html, /\.owner-name\s*\{[^}]*overflow-wrap:\s*anywhere/);
});

test('components show linked PR counts and legacy unknowns', () => {
  const page = pageHarness();
  assert.match(html, /<th class="num">Open<\/th><th class="num">Linked PR<\/th>/);
  const row = { component: 'sql', open: 2, linked_pr_open: 1, new: 0, fixed: 0,
    open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} };
  const summary = { existing_open: 2, severity_open: [], components: [row] };
  page.context.renderTable(summary);
  assert.equal(page.element('components').children[0].children[2].textContent, '1');
  row.linked_pr_open = null;
  page.context.renderTable(summary);
  assert.equal(page.element('components').children[0].children[2].textContent, '—');
  page.context.renderOpenNote(summary);
  assert.equal(page.element('open-note').hidden, false);
  assert.match(page.element('open-note').textContent, /linked PR count/);
});

test('current severity mix includes named and no-severity counts from the matching week', () => {
  const page = pageHarness();
  page.context.renderSeverity({ week_start: '2026-12-11', severity: 'all',
    severity_open: [{ severity: 'minor', open: 3 }, { severity: 'major', open: 2 }],
    severity_weeks: [{ week_start: '2026-12-11', open_by_severity: { minor: 3, major: 2 }, without_severity: 1 }],
    weeks: [], components: [] });
  assert.equal(page.element('severity-total').textContent, '6 open bugs');
  assert.deepEqual(page.element('severity-cards').children.map((card) => card.children[2].textContent),
    ['minor', 'major', 'No severity']);
  assert.deepEqual(page.element('severity-cards').children.map((card) => card.children[1].textContent),
    ['3', '2', '1']);
  assert.equal(page.element('severity-mix').children.length, 3);
  assert.deepEqual(page.element('severity-mix').children.map((segment) => segment.style.width),
    ['50%', '33.33333333333333%', '16.666666666666664%']);
});

test('selected severity emphasizes its row while mix still describes all selected repositories', () => {
  const page = pageHarness();
  page.context.renderSeverity({ week_start: '2026-12-11', severity: 'major',
    severity_open: [{ severity: 'minor', open: 3 }, { severity: 'major', open: 2 }],
    severity_weeks: [{ week_start: '2026-12-11', open_by_severity: { minor: 3, major: 2 }, without_severity: 1 }],
    weeks: [], components: [] });
  assert.match(page.element('severity-context').textContent, /all severities for selected repos/i);
  assert.equal(page.element('severity-total').textContent, '6 open bugs');
  assert.match(page.element('severity-cards').children[1].className, /is-selected/);
  assert.equal(page.element('severity-cards').children[0].children[1].textContent, '3');
});

test('major and critical severity cards receive emphasis alongside filter selection', () => {
  const page = pageHarness();
  page.context.renderSeverity({ week_start: '2026-12-11', severity: 'severity/major',
    severity_open: ['minor', 'moderate', 'major', 'critical'].map((severity) => ({ severity: 'severity/' + severity, open: 1 })),
    severity_weeks: [{ week_start: '2026-12-11',
      open_by_severity: { 'severity/minor': 1, 'severity/moderate': 1,
        'severity/major': 1, 'severity/critical': 1 }, without_severity: 0 }],
    weeks: [], components: [] });
  const cards = page.element('severity-cards').children;
  assert.equal(cards[0].className, 'sev');
  assert.equal(cards[1].className, 'sev');
  assert.match(cards[2].className, /is-major/);
  assert.match(cards[2].className, /is-selected/);
  assert.match(cards[3].className, /is-critical/);
  assert.equal(cards[4].className, 'sev');
});

test('divergent live severity counts suppress the current mix but retain live named cards', () => {
  const page = pageHarness();
  page.context.renderSeverity({ week_start: '2026-12-11', severity: 'all',
    severity_open: [{ severity: 'minor', open: 4 }, { severity: 'major', open: 2 }],
    severity_weeks: [{ week_start: '2026-12-11', open_by_severity: { minor: 2, major: 3 }, without_severity: 1 }],
    weeks: [], components: [] });
  assert.deepEqual(page.element('severity-cards').children.map((card) => card.children[1].textContent), ['4', '2']);
  assert.equal(page.element('severity-total').textContent, '');
  assert.equal(page.element('severity-mix').hidden, true);
  assert.equal(page.element('severity-mix').children.length, 0);
  assert.match(page.element('severity-context').textContent, /complete current mix unavailable.*current-week sync/i);
});

test('incomplete or nonmatching current severity snapshot has no proportions or total', () => {
  const page = pageHarness();
  const summary = { week_start: '2026-12-11', severity: 'all',
    severity_open: [{ severity: 'minor', open: 3 }], components: [], weeks: [],
    severity_weeks: [{ week_start: '2026-12-11', open_by_severity: null, without_severity: null }] };
  for (const row of [summary.severity_weeks[0],
    { week_start: '2026-12-04', open_by_severity: { minor: 3 }, without_severity: 1 },
    { week_start: '2026-12-11', open_by_severity: { minor: 3 }, without_severity: null },
    { week_start: '2026-12-11', open_by_severity: null, without_severity: 1 }]) {
    summary.severity_weeks = [row];
    page.context.renderSeverity(summary);
    assert.equal(page.element('severity-mix').hidden, true);
    assert.equal(page.element('severity-mix').children.length, 0);
    assert.equal(page.element('severity-total').textContent, '');
    assert.match(page.element('severity-context').textContent, /complete current mix unavailable.*current-week sync/i);
    assert.equal(page.element('severity-cards').children[0].children[1].textContent, '3');
  }
});

test('incomplete current mix keeps all-severity scope and active selection visible', () => {
  const page = pageHarness();
  page.context.renderSeverity({ week_start: '2026-12-11', severity: 'major',
    severity_open: [{ severity: 'minor', open: 4 }, { severity: 'major', open: 2 }],
    severity_weeks: [{ week_start: '2026-12-11', open_by_severity: null, without_severity: null }],
    weeks: [], components: [] });
  const copy = page.element('severity-context').textContent;
  assert.match(copy, /all severities for selected repos/i);
  assert.match(copy, /major selected/i);
  assert.match(copy, /complete current mix unavailable.*current-week sync/i);
  assert.match(page.element('severity-cards').children[1].className, /is-selected/);
});

test('severity history control toggles chart and preserves estimated history notes', () => {
  const page = pageHarness();
  const summary = { week_start: '2026-12-11', severity: 'all', components: [], weeks: [],
    severity_open: [{ severity: 'minor', open: 4 }], severity_weeks: [
      { week_start: '2026-12-04', open_by_severity: { minor: 3 }, without_severity: 1, estimated: true },
      { week_start: '2026-12-11', open_by_severity: { minor: 4 }, without_severity: 0 },
    ] };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderSeverity(summary);
  assert.equal(page.element('severity-history').attributes['aria-expanded'], 'false');
  assert.equal(page.element('severity-history-content').hidden, true);
  page.element('severity-history').listeners.get('click')();
  assert.equal(page.element('severity-history').attributes['aria-expanded'], 'true');
  assert.equal(page.element('severity-history-content').hidden, false);
  assert.match(page.element('severity-note').textContent, /estimates/);
  const zone = page.element('severity-chart').children[0].children.find((node) => node.attributes['data-week'] === '2026-12-04');
  zone.listeners.get('focus')({ target: zone });
  assert.match(page.document.body.children[0].children.map((line) => line.textContent).join(' '), /estimated/);
});

test('full movement history and expanded component mix start at latest week', () => {
  const page = pageHarness();
  assert.match(html, /id="movement-scroll"[^>]*class="chart-scroll movement-scroll"/);
  const weeks = Array.from({ length: 12 }, (_, index) => ({
    week_start: `2026-12-${String(index + 1).padStart(2, '0')}`,
    new_total: index + 1, fixed_total: 1,
    new_by_primary_component: { sql: index + 1 }, fixed_by_primary_component: {},
  }));
  const summary = { initialized: true, components: [{ component: 'sql' }], weeks };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.element('movement-scroll').scrollWidth = 1200;
  page.element('component-mix').scrollWidth = 900;
  page.context.renderMovement(summary);
  page.element('movement-history').listeners.get('click')();
  assert.equal(page.element('movement-scroll').scrollLeft, 1200);
  page.element('component-mix-toggle').listeners.get('click')();
  assert.equal(page.element('component-mix').scrollLeft, 900);
  page.element('movement-scroll').scrollLeft = 300;
  page.element('component-mix').scrollLeft = 200;
  page.context.renderMovement(summary);
  assert.equal(page.element('movement-scroll').scrollLeft, 300, 'redraw should preserve manual history scrolling');
  assert.equal(page.element('component-mix').scrollLeft, 200, 'redraw should preserve manual mix scrolling');
  page.element('movement-history').listeners.get('click')();
  page.element('component-mix').scrollLeft = 0;
  page.element('movement-history').listeners.get('click')();
  assert.equal(page.element('component-mix').scrollLeft, 900,
    'expanding history also brings an already-open component mix to the latest week');
});

test('primary new-component insight shows two leaders and degrades for one or zero groups', () => {
  const page = pageHarness();
  const summary = { week_start: '2026-12-11', severity: 'all', severity_open: [], severity_weeks: [],
    components: [], weeks: [{ week_start: '2026-12-11', new_total: 47,
      new_by_primary_component: { 'component/sql-infra': 25, 'component/ddl': 15, 'component/tikv': 7 } }] };
  page.context.renderSeverity(summary);
  assert.match(page.element('primary-components').textContent, /primary components.*sql-infra 25.*ddl 15.*40 of 47/i);
  summary.weeks[0].new_by_primary_component = { 'component/sql-infra': 25, 'component/ddl': 0 };
  page.context.renderSeverity(summary);
  assert.match(page.element('primary-components').textContent, /primary component.*sql-infra 25/i);
  assert.doesNotMatch(page.element('primary-components').textContent, /ddl/);
  summary.weeks[0].new_by_primary_component = {};
  page.context.renderSeverity(summary);
  assert.equal(page.element('primary-components').hidden, true);
});

test('component table has labeled mobile metrics and keyboard severity tooltip without chips', () => {
  const page = pageHarness();
  page.context.renderTable({ severity_open: [{ severity: 'major', open: 1 }], components: [
    { component: 'sql', open: 2, linked_pr_open: null, new: 1, fixed: 0,
      open_by_severity: { major: 1 }, new_by_severity: { major: 1 }, fixed_by_severity: {} },
  ] });
  const row = page.element('components').children[0];
  assert.deepEqual(row.children.slice(1).map((cell) => cell.attributes['data-label']),
    ['Open', 'Linked PR', 'New', 'Fixed']);
  assert.equal(row.children[2].textContent, '—');
  assert.equal(row.children[3].children.length, 0);
  const button = row.children[0].children[1];
  button.listeners.get('focus')({ target: button });
  assert.match(page.document.body.children[0].children.map((line) => line.textContent).join(' '), /New 1.*major 1/);
  const description = row.children[0].children[2];
  assert.equal(button.attributes['aria-describedby'], description.id);
  assert.match(description.className, /sr-only/);
  assert.match(description.textContent, /Open 2.*major 1.*New 1.*major 1.*Fixed 0/);
  assert.match(html, /@media \(max-width: 720px\)[\s\S]*#components td\.num::before[\s\S]*attr\(data-label\)/);
});

test('drawer is modal and traps forward and reverse Tab within its controls', () => {
  const page = pageHarness();
  assert.match(html, /id="issue-panel"[^>]*aria-modal="true"/);
  const summary = { initialized: true, severity_open: [], issues: [], components: [
    { component: 'sql', open: 1, new: 0, fixed: 0, open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} },
  ] };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderTable(summary);
  page.element('components').children[0].listeners.get('click')({});
  assert.equal(page.element('main').inert, true);
  const first = page.element('issue-close');
  const middle = page.element('issue-set');
  const last = page.element('last-issue-link');
  page.element('issue-panel').focusable = [first, middle, last];
  let prevented = 0;
  const keydown = page.listeners.get('keydown');
  last.focus();
  keydown({ key: 'Tab', shiftKey: false, preventDefault() { prevented++; } });
  assert.equal(page.document.activeElement, first);
  first.focus();
  keydown({ key: 'Tab', shiftKey: true, preventDefault() { prevented++; } });
  assert.equal(page.document.activeElement, last);
  middle.focus();
  keydown({ key: 'Tab', shiftKey: false, preventDefault() { prevented++; } });
  assert.equal(page.document.activeElement, middle, 'interior focus follows native Tab');
  assert.equal(prevented, 2);
  page.element('issue-close').listeners.get('click')();
  assert.equal(page.element('main').inert, false);
  assert.equal(page.document.activeElement, page.element('components').children[0].children[0].children[1]);
});

test('drawer clears modal background state after Escape, backdrop, and uninitialized data', () => {
  const page = pageHarness();
  const summary = { initialized: true, severity_open: [], issues: [], components: [
    { component: 'sql', open: 1, new: 0, fixed: 0, open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} },
  ] };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderTable(summary);
  const open = () => page.element('components').children[0].listeners.get('click')({});
  open();
  page.listeners.get('keydown')({ key: 'Escape' });
  assert.equal(page.element('main').inert, false);
  assert.equal(page.document.activeElement, page.element('components').children[0].children[0].children[1]);
  open();
  page.element('issue-backdrop').listeners.get('click')();
  assert.equal(page.element('main').inert, false);
  assert.equal(page.document.activeElement, page.element('components').children[0].children[0].children[1]);
  open();
  vm.runInContext('currentSummary = null', page.context);
  page.context.renderIssues();
  assert.equal(page.element('main').inert, false);
  assert.equal(page.element('issue-panel').hidden, true);
  assert.equal(page.document.activeElement, page.element('repo'));
});

test('uninitialized API response moves focus out of its closed drawer', async () => {
  const page = pageHarness();
  const summary = { initialized: true, severity_open: [], issues: [], components: [
    { component: 'sql', open: 1, new: 0, fixed: 0, open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} },
  ] };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderTable(summary);
  page.element('components').children[0].listeners.get('click')({});
  assert.equal(page.document.activeElement, page.element('issue-close'));
  page.context.fetch = async () => ({ ok: true, json: async () => ({
    initialized: false, repo: 'all', repos: [], repos_needing_init: [],
  }) });
  await page.context.load(false);
  assert.equal(page.element('issue-panel').hidden, true);
  assert.equal(page.element('main').inert, false);
  assert.equal(page.document.activeElement, page.element('repo'));
});

test('disappearing selected component moves focus out of its closed drawer', () => {
  const page = pageHarness();
  const summary = { initialized: true, severity_open: [], issues: [], components: [
    { component: 'sql', open: 1, new: 0, fixed: 0, open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} },
  ] };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderTable(summary);
  page.element('components').children[0].listeners.get('click')({});
  assert.equal(page.document.activeElement, page.element('issue-close'));
  const updated = { initialized: true, severity_open: [], issues: [], components: [
    { component: 'ddl', open: 2, new: 0, fixed: 0, open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} },
  ] };
  page.context.mockUpdated = updated;
  vm.runInContext('currentSummary = mockUpdated', page.context);
  page.context.renderIssues();
  assert.equal(page.element('issue-panel').hidden, true);
  assert.equal(page.element('main').inert, false);
  assert.equal(page.document.activeElement, page.element('repo'));
});

test('drawer overlays without shrinking main and backdrop closes with focus restoration', () => {
  const page = pageHarness();
  assert.doesNotMatch(html, /body\.drawer-open main\s*\{/);
  assert.match(html, /@media \(max-width: 720px\)[\s\S]*\.drawer\s*\{[^}]*bottom:/);
  const summary = { initialized: true, severity_open: [], issues: [], components: [
    { component: 'sql', open: 1, new: 0, fixed: 0, open_by_severity: {}, new_by_severity: {}, fixed_by_severity: {} },
  ] };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderTable(summary);
  page.element('components').children[0].listeners.get('click')({});
  assert.equal(page.element('issue-backdrop').hidden, false);
  page.element('issue-backdrop').listeners.get('click')();
  assert.equal(page.element('issue-panel').hidden, true);
  assert.equal(page.document.activeElement, page.element('components').children[0].children[0].children[1]);
});

test('weekly count cards show the inclusive date range', () => {
  const page = pageHarness();
  page.context.renderCards({ week_start: '2026-12-25', existing_open: 4,
    new_this_week: 2, fixed_this_week: 1, severity_open: [] });
  const cards = page.element('totals').children;
  assert.ok(!cards[0].children.some((child) => child.className === 'week-range'), 'the open count has no week range');
  assert.equal(cards[1].children[2].textContent, '2026-12-25 to 2026-12-31');
  assert.equal(cards[2].children[2].textContent, '2026-12-25 to 2026-12-31');
});

test('week menu defaults to current and requests a selected older week', async () => {
  const page = pageHarness();
  page.context.fillWeeks([
    { week_start: '2026-12-04' }, { week_start: '2026-12-11' }, { week_start: '2026-12-18' },
  ]);
  const week = page.element('week');
  assert.equal(week.value, 'current');
  assert.deepEqual(week.children.map((option) => option.value), ['current', '2026-12-11', '2026-12-04']);
  week.value = '2026-12-04';
  let request;
  page.context.fetch = async (url) => {
    request = url;
    return { ok: true, json: async () => ({ initialized: false, repo: 'all', repos: [], repos_needing_init: [] }) };
  };
  await week.listeners.get('change')();
  assert.match(request, /week=2026-12-04/);
  week.value = 'current';
  await week.listeners.get('change')();
  assert.doesNotMatch(request, /week=/);
});

test('a shared URL restores week, repo, and multiple severities before loading', async () => {
  const severity = JSON.stringify(['severity/major', 'severity/critical']);
  const page = pageHarness('http://example.test/?week=2026-12-18&repo=pingcap%2Ftidb&severity=' + encodeURIComponent(severity));
  assert.equal(page.element('week').value, '2026-12-18');
  assert.equal(page.element('repo').value, 'pingcap/tidb');
  assert.equal(page.element('severity').value, severity);
  let request = '';
  page.context.fetch = async (url) => {
    request = url;
    return { ok: true, json: async () => ({ initialized: false, repo: 'pingcap/tidb', repos: [], repos_needing_init: [] }) };
  };
  await page.context.load(false);
  assert.equal(new URL(request, 'http://example.test').searchParams.get('week'), '2026-12-18');
  assert.equal(new URL(request, 'http://example.test').searchParams.get('repo'), 'pingcap/tidb');
  assert.equal(new URL(request, 'http://example.test').searchParams.get('severity'), severity);
});

test('filter changes update a shareable URL and browser navigation restores controls', () => {
  const page = pageHarness('http://example.test/?keep=1#chart');
  const requests = [];
  page.context.fetch = (url) => { requests.push(url); return new Promise(() => {}); };
  page.element('week').value = '2026-12-18';
  page.element('week').listeners.get('change')();
  page.element('repo').value = 'pingcap/tidb';
  page.element('repo').listeners.get('change')();
  page.context.fillSeverities(['severity/major', 'severity/critical'], ['severity/major']);
  page.element('severity-options').children[2].listeners.get('click')();
  const url = page.context.window.location;
  assert.equal(url.searchParams.get('week'), '2026-12-18');
  assert.equal(url.searchParams.get('repo'), 'pingcap/tidb');
  assert.equal(url.searchParams.get('severity'), '["severity/major","severity/critical"]');
  assert.equal(url.searchParams.get('keep'), '1');
  assert.equal(url.hash, '#chart');
  assert.equal(page.context.window.history.calls.length, 3);
  page.context.window.location = new URL('http://example.test/?week=current&repo=all&severity=all');
  page.windowListeners.get('popstate')();
  assert.equal(page.element('week').value, 'current');
  assert.equal(page.element('repo').value, 'all');
  assert.equal(page.element('severity').value, 'all');
  assert.equal(page.context.window.history.calls.length, 3, 'popstate must not push another entry');
  assert.equal(new URL(requests.at(-1), 'http://example.test').searchParams.get('week'), null);
  assert.equal(new URL(requests.at(-1), 'http://example.test').searchParams.get('repo'), 'all');
  assert.equal(new URL(requests.at(-1), 'http://example.test').searchParams.get('severity'), 'all');
});

test('week menu accepts a browser HTMLCollection for its options', () => {
  const page = pageHarness();
  const week = page.element('week');
  let options = [];
  Object.defineProperty(week, 'children', {
    get() { return { [Symbol.iterator]: function* () { yield* options; } }; },
  });
  week.replaceChildren = (...children) => { options = children; };
  week.appendChild = (child) => { options.push(child); };
  page.context.fillWeeks([{ week_start: '2026-12-18' }, { week_start: '2026-12-25' }]);
  assert.deepEqual(options.map((option) => option.value), ['current', '2026-12-18']);
});

test('historical cards compare with the week immediately before the selection', () => {
  const page = pageHarness();
  page.context.renderCards({ week_start: '2026-12-11', existing_open: 10,
    new_this_week: 8, fixed_this_week: 4, severity_open: [], weeks: [
      { week_start: '2026-12-04', new_total: 5, fixed_total: 6 },
      { week_start: '2026-12-11', new_total: 8, fixed_total: 4 },
      { week_start: '2026-12-18', new_total: 20, fixed_total: 10 },
    ] });
  const cards = page.element('totals').children;
  assert.match(cards[1].children.map((child) => child.textContent).join(' '), /↑ 3 from previous week/);
  assert.match(cards[2].children.map((child) => child.textContent).join(' '), /↓ 2 from previous week/);
});

test('headline distinguishes signed weekly net flow from the open snapshot', () => {
  const page = pageHarness();
  const summary = { week_start: '2026-12-11', existing_open: 842, new_this_week: 47,
    fixed_this_week: 14, severity_open: [], weeks: [] };
  for (const [incoming, resolved, expected] of [[47, 14, '+33'], [9, 14, '−5'], [14, 14, '0']]) {
    summary.new_this_week = incoming;
    summary.fixed_this_week = resolved;
    page.context.renderCards(summary);
    const headline = page.element('totals').children[0];
    assert.equal(headline.children[0].textContent, '842');
    assert.equal(headline.children[1].textContent, 'open bugs');
    assert.ok(headline.children.map((child) => child.textContent).join(' ').includes(expected + ' net flow this week'));
  }
  summary.existing_open = null;
  summary.new_this_week = null;
  page.context.renderCards(summary);
  assert.equal(page.element('totals').children[0].children[0].textContent, '—');
  assert.ok(!page.element('totals').children[0].children.map((child) => child.textContent).join(' ').includes('NaN'));
  assert.ok(!page.element('totals').children[0].children.map((child) => child.textContent).join(' ').includes('net flow'));
});

test('headline totals and priority counts open their matching issue lists', () => {
  const page = pageHarness();
  const summary = {
    initialized: true, severity: 'all', week_start: '2026-12-11', components: [], weeks: [],
    existing_open: 4, new_this_week: 2, fixed_this_week: 3,
    severity_open: [
      { severity: 'severity/critical', open: 1 },
      { severity: 'severity/major', open: 2 },
      { severity: 'severity/moderate', open: 1 },
    ],
    new_by_severity: { 'severity/critical': 1, 'severity/major': 1 },
    fixed_by_severity: { 'severity/critical': 1, 'severity/major': 1, 'severity/moderate': 1 },
    issues: [
      ownerIssue({ number: 1, severity: 'severity/critical', open: true, new: true, fixed: false }),
      ownerIssue({ number: 2, severity: 'severity/major', open: true, new: true, fixed: false }),
      ownerIssue({ number: 3, severity: 'severity/major', open: true, new: false, fixed: true }),
      ownerIssue({ number: 4, severity: 'severity/moderate', open: true, new: false, fixed: true }),
      ownerIssue({ number: 5, severity: 'severity/critical', open: false, new: false, fixed: true }),
    ],
  };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderCards(summary);
  for (const [cardIndex, buttonIndex, count, label] of [
    [0, 0, '4', 'Open bugs'], [1, 0, '2', 'New this week'], [2, 0, '3', 'Fixed this week'],
    [0, 1, '1', 'Open bugs · critical'], [0, 2, '2', 'Open bugs · major'],
    [1, 1, '1', 'New this week · critical'], [1, 2, '1', 'New this week · major'],
    [2, 1, '1', 'Fixed this week · critical'], [2, 2, '1', 'Fixed this week · major'],
  ]) {
    const card = page.element('totals').children[cardIndex];
    const button = buttonIndex === 0 ? card.children[0]
      : card.children.find((child) => child.className === 'priority-breakdown').children[buttonIndex];
    button.listeners.get('click')();
    assert.equal(page.element('issue-name').textContent, label);
    assert.equal(page.element('issue-count').textContent, count);
    assert.equal(page.element('issues').children.length, Number(count));
    assert.equal(page.element('issue-set-control').hidden, true);
    page.element('issue-close').listeners.get('click')();
    assert.equal(page.document.activeElement, button);
  }
});

test('priority counts explicitly belong to each headline total', () => {
  const page = pageHarness();
  const summary = { week_start: '2026-12-11', severity: 'all', existing_open: 842,
    new_this_week: 47, fixed_this_week: 14, weeks: [],
    severity_open: [{ severity: 'severity/critical', open: 35 }, { severity: 'severity/major', open: 238 }],
    new_by_severity: { 'severity/critical': 2, 'severity/major': 11 },
    fixed_by_severity: { 'severity/critical': 0, 'severity/major': 4 } };
  page.context.renderCards(summary);
  const cards = page.element('totals').children;
  for (const [card, critical, major] of [
    [cards[0], 35, 238], [cards[1], 2, 11], [cards[2], 0, 4],
  ]) {
    const breakdown = card.children.find((child) => child.className === 'priority-breakdown');
    assert.ok(breakdown, 'each total has a priority breakdown');
    const lines = breakdown.children.map((child) => child.textContent).join(' ');
    assert.equal(breakdown.children[0].textContent, 'Includes');
    assert.doesNotMatch(lines, /Of \d+ (open|new|fixed) bugs/);
    assert.match(lines, new RegExp(`${critical} Critical`));
    assert.match(lines, new RegExp(`${major} Major`));
  }
  assert.ok(cards[0].children.some((child) => child.className === 'net-flow'));
  assert.match(cards[0].children.find((child) => child.className === 'net-flow').textContent,
    /47 new.*14 fixed/);
});

test('filtered or unknown totals do not claim a priority subset', () => {
  const page = pageHarness();
  const summary = { week_start: '2026-12-11', severity: 'severity/major', existing_open: 238,
    new_this_week: 11, fixed_this_week: 4, weeks: [],
    severity_open: [{ severity: 'severity/critical', open: 35 }, { severity: 'severity/major', open: 238 }],
    new_by_severity: { 'severity/major': 11 }, fixed_by_severity: { 'severity/major': 4 } };
  page.context.renderCards(summary);
  assert.ok(page.element('totals').children.every((card) =>
    !card.children.some((child) => child.className === 'priority-breakdown')));
  summary.severity = 'all';
  summary.existing_open = null;
  summary.severity_open[0].open = null;
  page.context.renderCards(summary);
  assert.ok(!page.element('totals').children[0].children.some((child) => child.className === 'priority-breakdown'));
});

test('new and fixed cards compare their events with the previous weekly row', () => {
  const page = pageHarness();
  const summary = { week_start: '2026-12-11', existing_open: 10, new_this_week: 8,
    fixed_this_week: 4, severity_open: [], weeks: [
      { week_start: '2026-12-04', new_total: 5, fixed_total: 6 },
      { week_start: '2026-12-11', new_total: 8, fixed_total: 4 },
    ] };
  page.context.renderCards(summary);
  let cards = page.element('totals').children;
  assert.match(cards[1].children.map((child) => child.textContent).join(' '), /↑ 3 from previous week/);
  assert.match(cards[2].children.map((child) => child.textContent).join(' '), /↓ 2 from previous week/);
  summary.new_this_week = 5;
  page.context.renderCards(summary);
  cards = page.element('totals').children;
  assert.match(cards[1].children.map((child) => child.textContent).join(' '), /same as previous week/);
  summary.weeks = summary.weeks.slice(1);
  page.context.renderCards(summary);
  assert.ok(!page.element('totals').children[1].children.map((child) => child.textContent).join(' ').includes('previous week'));
});

test('week comparisons use neutral arrows for up and down', () => {
  const page = pageHarness();
  const summary = { week_start: '2026-12-11', existing_open: 10, new_this_week: 8,
    fixed_this_week: 4, severity_open: [], weeks: [
      { week_start: '2026-12-04', new_total: 5, fixed_total: 6 },
      { week_start: '2026-12-11', new_total: 8, fixed_total: 4 },
    ] };
  page.context.renderCards(summary);
  let cards = page.element('totals').children;
  assert.equal(cards[1].children[3].textContent, '↑ 3 from previous week');
  assert.equal(cards[1].children[3].className, 'week-comparison');
  assert.equal(cards[2].children[3].textContent, '↓ 2 from previous week');
  assert.equal(cards[2].children[3].className, 'week-comparison');

  summary.new_this_week = 3;
  summary.fixed_this_week = 8;
  page.context.renderCards(summary);
  cards = page.element('totals').children;
  assert.equal(cards[1].children[3].textContent, '↓ 2 from previous week');
  assert.equal(cards[1].children[3].className, 'week-comparison');
  assert.equal(cards[2].children[3].textContent, '↑ 2 from previous week');
  assert.equal(cards[2].children[3].className, 'week-comparison');
});

test('movement shows recent weeks, full history, and the last two filtered event rows', () => {
  const page = pageHarness();
  const weeks = Array.from({ length: 16 }, (_, index) => ({
    week_start: `2026-${String(8 + Math.floor(index / 4)).padStart(2, '0')}-${String(1 + index % 4 * 7).padStart(2, '0')}`,
    new_total: index + 1, fixed_total: index % 2,
    new_by_primary_component: { sql: index + 1 }, fixed_by_primary_component: {},
  }));
  const summary = { initialized: true, severity: 'major', components: [{ component: 'sql' }],
    severity_open: [], severity_weeks: [], weeks };
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderMovement(summary);
  const chartWeeks = () => page.element('new-chart').children[0].children
    .filter((node) => node.attributes['data-week']).map((node) => node.attributes['data-week']);
  assert.deepEqual(chartWeeks(), weeks.slice(-8).map((week) => week.week_start));
  const pairedBars = page.element('new-chart').children[0].children.filter((node) => node.attributes['data-series']);
  assert.equal(pairedBars.length, 16);
  assert.equal(pairedBars[0].attributes['data-series'], 'new');
  assert.equal(pairedBars[1].attributes['data-series'], 'fixed');
  assert.equal(page.element('component-mix').hidden, true);
  page.element('component-mix-toggle').listeners.get('click')();
  assert.equal(page.element('component-mix-toggle').attributes['aria-expanded'], 'true');
  assert.equal(page.element('component-mix').hidden, false);
  assert.match(page.element('movement-summary').textContent, /New 31 · Fixed 1 · \+30 net flow/);
  page.context.window.innerWidth = 390;
  page.windowListeners.get('resize')();
  assert.deepEqual(chartWeeks(), weeks.slice(-4).map((week) => week.week_start));
  const toggle = page.element('movement-history');
  toggle.listeners.get('click')();
  assert.equal(toggle.attributes['aria-expanded'], 'true');
  assert.deepEqual(chartWeeks(), weeks.map((week) => week.week_start));
  toggle.listeners.get('click')();
  assert.equal(toggle.attributes['aria-expanded'], 'false');
  assert.equal(chartWeeks().length, 4);
  summary.weeks = weeks.slice(-2).map((week) => ({ ...week, new_total: 2, fixed_total: 4 }));
  page.context.renderMovement(summary);
  assert.match(page.element('movement-summary').textContent, /New 4 · Fixed 8 · −4 net flow/,
    'the callout recalculates from the selected summary');
});

test('two-week movement callout waits for two known event totals', () => {
  const page = pageHarness();
  const summary = { components: [], weeks: [{ week_start: '2026-12-04', new_total: 3, fixed_total: 1 }] };
  page.context.renderMovement(summary);
  assert.equal(page.element('movement-summary').hidden, true);
  summary.weeks.push({ week_start: '2026-12-11', new_total: null, fixed_total: 2 });
  page.context.renderMovement(summary);
  assert.equal(page.element('movement-summary').hidden, true);
});

test('empty movement hides its component detail control', () => {
  const page = pageHarness();
  page.context.renderMovement({ components: [], weeks: [] });
  assert.equal(page.element('component-mix-toggle').hidden, true);
  assert.equal(page.element('new-chart').children[0].textContent, 'No movement data for this range');
});

test('each movement week has one keyboard tooltip target', () => {
  const page = pageHarness();
  page.context.renderMovement({ components: [], weeks: [
    { week_start: '2026-12-04', new_total: 3, fixed_total: 1 },
    { week_start: '2026-12-11', new_total: 2, fixed_total: 4 },
  ] });
  const focusable = page.element('new-chart').children[0].children
    .filter((node) => node.attributes.tabindex === '0');
  assert.deepEqual(focusable.map((node) => node.attributes['data-week']),
    ['2026-12-04', '2026-12-11']);
  focusable[0].listeners.get('focus')({ target: focusable[0] });
  assert.deepEqual(page.document.body.children[0].children.map((node) => node.textContent),
    ['2026-12-04 to 2026-12-10', 'New 3', 'Fixed 1']);
});

test('two zero-count weeks describe a quiet recorded period', () => {
  const page = pageHarness();
  page.context.renderMovement({ components: [], weeks: [
    { week_start: '2026-12-04', new_total: 0, fixed_total: 0 },
    { week_start: '2026-12-11', new_total: 0, fixed_total: 0 },
  ] });
  assert.match(page.element('movement-summary').textContent, /0 net flow/);
  assert.match(page.element('new-chart').children[0].textContent, /No new or fixed bugs recorded/);
  assert.doesNotMatch(page.element('movement-note').textContent, /after issue events are synced/);
});

test('severity legend and chart series use matching solid strokes', () => {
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
    assert.equal(mark.children[0].attributes['stroke-dasharray'], undefined);
    assert.equal(chartLines[index].attributes['stroke-dasharray'], undefined);
    assert.equal(mark.children[0].attributes.stroke, chartLines[index].attributes.stroke);
  }
});

test('severity colors are distinct and readable against the chart background', () => {
  const page = pageHarness();
  const colors = ['minor', 'moderate', 'major', 'critical', 'No severity']
    .map((name) => page.context.severityColor(name));
  const rgb = colors.map((color) => color.slice(1).match(/../g).map((part) => parseInt(part, 16)));
  function contrast(channels) {
    const linear = channels.map((value) => {
      const normalized = value / 255;
      return normalized <= 0.04045 ? normalized / 12.92 : ((normalized + 0.055) / 1.055) ** 2.4;
    });
    const luminance = linear.reduce((sum, value, index) => sum + value * [0.2126, 0.7152, 0.0722][index], 0);
    return 1.05 / (luminance + 0.05);
  }
  for (let first = 0; first < rgb.length; first++) {
    assert.ok(contrast(rgb[first]) >= 4.5, `${colors[first]} is too faint on white`);
    for (let second = first + 1; second < rgb.length; second++) {
      const distance = Math.hypot(...rgb[first].map((value, index) => value - rgb[second][index]));
      assert.ok(distance >= 75, `${colors[first]} and ${colors[second]} are too similar`);
    }
  }
});

test('movement keys sit beside their own charts', () => {
  const panel = html.split('<h2>Weekly movement</h2>')[1].split('<p id="movement-note"')[0];
  const positions = ['id="movement-key"', 'id="new-chart"', 'id="component-key"', 'id="component-chart"']
    .map((id) => panel.indexOf(id));
  assert.ok(positions.every((position) => position >= 0), 'both movement charts and keys exist');
  assert.ok(positions.every((position, index) => index === 0 || position > positions[index - 1]), 'each key precedes its chart');
});

test('movement hover shows both totals for the hovered week', () => {
  const page = pageHarness();
  const summary = {
    components: [{ component: 'sql' }],
    weeks: [
      { week_start: '2026-12-04', new_total: 3, fixed_total: 2,
        new_by_primary_component: { sql: 3 }, fixed_by_primary_component: { sql: 2 } },
      { week_start: '2026-12-11', new_total: 4, fixed_total: 1,
        new_by_primary_component: { sql: 4 }, fixed_by_primary_component: { sql: 1 } },
    ],
  };
  page.context.renderMovement(summary);
  const zone = page.element('new-chart').children[0].children.find((node) => node.attributes['data-week'] === '2026-12-04');
  assert.ok(zone, 'the first week has a hover area');
  zone.listeners.get('mouseenter')({ target: zone, clientX: 100, clientY: 100 });
  const lines = page.document.body.children[0].children.map((node) => node.textContent);
  assert.equal(lines[0], '2026-12-04 to 2026-12-10');
  assert.ok(lines.some((line) => line.startsWith('New 3')));
  assert.ok(lines.some((line) => line.startsWith('Fixed 2')));
});

test('severity hover shows every series for the hovered week', () => {
  const page = pageHarness();
  page.context.renderSeverity({
    severity: 'all', severity_open: [{ severity: 'minor' }, { severity: 'major' }],
    severity_weeks: [
      { week_start: '2026-12-04', open_by_severity: { minor: 3, major: 2 }, without_severity: 1, estimated: true },
      { week_start: '2026-12-11', open_by_severity: { minor: 4, major: 1 }, without_severity: 0 },
    ],
  });
  const zone = page.element('severity-chart').children[0].children.find((node) => node.attributes['data-week'] === '2026-12-04');
  assert.ok(zone, 'the first week has a hover area');
  zone.listeners.get('mouseenter')({ target: zone, clientX: 100, clientY: 100 });
  const lines = page.document.body.children[0].children.map((node) => node.textContent);
  assert.equal(lines[0], '2026-12-04 to 2026-12-10 (estimated)');
  assert.ok(lines.includes('minor 3'));
  assert.ok(lines.includes('major 2'));
  assert.ok(lines.includes('No severity 1'));
});

test('severity hover follows the visual top-to-bottom order for each week', () => {
  const page = pageHarness();
  page.context.renderSeverity({ severity: 'all',
    severity_open: [{ severity: 'minor' }, { severity: 'moderate' }, { severity: 'major' }],
    severity_weeks: [
      { week_start: '2026-12-04', open_by_severity: { minor: 3, moderate: 8, major: 5 }, without_severity: 2 },
      { week_start: '2026-12-11', open_by_severity: { minor: 9, moderate: 4, major: 5 }, without_severity: 1 },
    ],
  });
  const zones = page.element('severity-chart').children[0].children.filter((node) => node.attributes['data-week']);
  zones[0].listeners.get('mouseenter')({ target: zones[0], clientX: 100, clientY: 100 });
  assert.deepEqual(page.document.body.children[0].children.map((node) => node.textContent),
    ['2026-12-04 to 2026-12-10', 'moderate 8', 'major 5', 'minor 3', 'No severity 2']);
  zones[1].listeners.get('mouseenter')({ target: zones[1], clientX: 100, clientY: 100 });
  assert.deepEqual(page.document.body.children[0].children.map((node) => node.textContent),
    ['2026-12-11 to 2026-12-17', 'minor 9', 'major 5', 'moderate 4', 'No severity 1']);
});

test('movement bars and severity lines use week hover areas with a solid guide', () => {
  const page = pageHarness();
  const weeks = [
    { week_start: '2026-12-04', new_total: 3, fixed_total: 2,
      new_by_primary_component: { sql: 3 }, fixed_by_primary_component: { sql: 2 } },
    { week_start: '2026-12-11', new_total: 4, fixed_total: 1,
      new_by_primary_component: { sql: 4 }, fixed_by_primary_component: { sql: 1 } },
  ];
  page.context.renderMovement({ components: [{ component: 'sql' }], weeks });
  page.context.renderSeverity({ severity: 'all', severity_open: [{ severity: 'minor' }],
    severity_weeks: weeks.map((week) => ({ week_start: week.week_start, open_by_severity: { minor: 3 }, without_severity: 0 })) });
  for (const id of ['new-chart', 'severity-chart']) {
    const children = page.element(id).children[0].children;
    const zones = children.filter((node) => node.id === 'rect' && node.attributes['data-week']);
    const guide = children.find((node) => node.id === 'line' && node.attributes['data-guide'] === 'week');
    assert.equal(zones.length, 2, `${id} needs one hover area per week`);
    assert.equal(children.filter((node) => node.id === 'circle').length, 0, `${id} still has point dots`);
    assert.equal(children.filter((node) => node.id === 'line' && node.attributes.tabindex === '0').length, 0,
      `${id} still has line hover targets`);
    assert.equal(guide.attributes['stroke-dasharray'], undefined, `${id} guide should be solid`);
    zones[1].listeners.get('mouseenter')({ target: zones[1], clientX: 100, clientY: 100 });
    assert.equal(guide.attributes.visibility, 'visible');
    assert.equal(Number(guide.attributes.x1), Number(zones[1].attributes['data-x']));
    zones[1].listeners.get('mouseleave')();
    assert.equal(guide.attributes.visibility, 'hidden');
  }
  const bars = page.element('component-chart').children[0].children.filter((node) => node.id === 'rect');
  assert.ok(bars.length > 0);
  assert.ok(bars.every((bar) => bar.children.every((child) => child.id !== 'title')),
    'native SVG titles duplicate the custom tooltip');
});

test('recent and full movement keep readable geometry while severity redraws on resize', () => {
  const page = pageHarness();
  const weeks = Array.from({ length: 16 }, (_, index) => ({
    week_start: `2026-${String(8 + Math.floor(index / 4)).padStart(2, '0')}-${String(1 + (index % 4) * 7).padStart(2, '0')}`,
    new_total: index + 2, fixed_total: index + 1,
    new_by_primary_component: { sql: index + 2 }, fixed_by_primary_component: { sql: index + 1 },
  }));
  const summary = { initialized: true, severity: 'all', components: [{ component: 'sql' }], weeks,
    severity_open: [{ severity: 'minor' }],
    severity_weeks: weeks.map((week, index) => ({ week_start: week.week_start,
      open_by_severity: { minor: index + 1 }, without_severity: 0 })) };
  page.element('new-chart').clientWidth = 280;
  page.element('severity-chart').clientWidth = 280;
  page.context.mockSummary = summary;
  vm.runInContext('currentSummary = mockSummary', page.context);
  page.context.renderMovement(summary);
  page.context.renderSeverity(summary);
  assert.ok(Number(page.element('new-chart').children[0].attributes.width) >= 64 + 8 * 66,
    'movement bars retain a readable minimum width inside the scroll panel');
  assert.ok(Number(page.element('severity-chart').children[0].attributes.viewBox.split(' ')[2]) <= 280);
  const bars = page.element('component-chart').children[0].children.filter((node) => node.id === 'rect');
  assert.ok(Number(bars[1].attributes.x) + Number(bars[1].attributes.width) < Number(bars[2].attributes.x), 'neighboring weeks overlap');
  const labels = page.element('component-chart').children[0].children.filter((node) => node.id === 'text');
  assert.equal(labels.length, 8, 'recent component mix labels each visible week');
  assert.ok(page.windowListeners.has('resize'), 'resize should rerender chart geometry');
  page.element('new-chart').clientWidth = 520;
  page.element('severity-chart').clientWidth = 520;
  page.windowListeners.get('resize')();
  assert.ok(Number(page.element('new-chart').children[0].attributes.width) >= 520);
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
    const bars = Object.fromEntries(page.element('component-chart').children[0].children
      .filter((node) => node.id === 'rect')
      .map((node) => [node.attributes['aria-label'].match(/ (?:New|Fixed) (.+) \d+$/)[1], node.attributes.fill]));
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
    const bars = Object.fromEntries(page.element('component-chart').children[0].children
      .filter((node) => node.id === 'rect')
      .map((node) => [node.attributes['aria-label'].match(/ (?:New|Fixed) (.+) \d+$/)[1], node.attributes.fill]));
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
