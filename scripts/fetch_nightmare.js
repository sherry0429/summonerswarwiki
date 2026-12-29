/**
 * swlens.io 数据采集（通过 CDP 接管 Chrome）
 *
 * 分两个阶段，依次执行，也可以单独跑：
 *
 *   [1] nightmare 对局数据
 *       读取 <input> 里的 monster_id，把 get_monster_nightmare_combos 的 p_monster_id
 *       依次替换，响应保存成 bak/nightmare/nightmare_<id>.json
 *
 *   [2] 怪物图标图片
 *       读取 <monsters> 里每个 monster 的 image_filename，从
 *       https://www.swlens.io/game-icons/monsters/<image_filename> 下载，
 *       保存成 bak/images/<id>.png
 *
 * 所有请求都在 swlens 页面的上下文里用 fetch 发出（credentials: 'include'），
 * 借用浏览器的 cookie 和 Vercel 验证痕迹，避免被防护拦截。
 *
 * 前提：
 *   Chrome 用 --remote-debugging-port=9222 启动，并在该窗口登录 swlens。
 *
 * 用法：
 *   node scripts/fetch_nightmare.js                    # 两个阶段都跑
 *   node scripts/fetch_nightmare.js --only nightmare   # 只跑对局数据
 *   node scripts/fetch_nightmare.js --only images      # 只跑图片
 *
 * 参数见下方 DEFAULTS / parseArgs。运行时会持续输出进度条、
 * 当前 id、平均耗时和剩余时间估算。
 */

'use strict';

const fs = require('fs');
const path = require('path');
const { WebSocket } = require(resolveWs());
const ROOT = path.join(__dirname, '..');

// ws 是唯一的第三方依赖（CDP 用 websocket）。依次尝试：本地 node_modules、脚本目录、/tmp/swlens_ws
function resolveWs() {
  const candidates = [
    'ws',
    path.join(__dirname, 'node_modules', 'ws'),
    path.join(__dirname, '..', 'node_modules', 'ws'),
    '/tmp/swlens_ws/node_modules/ws',
  ];
  for (const c of candidates) {
    try { require.resolve(c); return c; } catch {}
  }
  console.error('缺少依赖 ws。安装： npm install ws   （或 npm install ws --prefix /tmp/swlens_ws）');
  process.exit(1);
}

const ORIGIN = 'https://www.swlens.io';

const DEFAULTS = {
  only: 'all',                                  // all | nightmare | images
  input: path.join(ROOT, 'bak', 'get_top_monsters_by_stat.json'),
  monsters: path.join(ROOT, 'bak', 'monsters.json'),
  nightmareDir: path.join(ROOT, 'bak', 'nightmare'),
  imagesDir: path.join(ROOT, 'bak', 'images'),
  imagePathPrefix: '/game-icons/monsters/',      // 图标 URL 前缀
  period: 's39',
  limit: 20,
  minPicks: 3,
  delay: 300,
  imageDelay: 100,
  endpoint: 'http://127.0.0.1:9222',
  retries: 2,
  skipExisting: true,
  browse: false,
  waitSeconds: 60,
  apiPath: '/api/public/rest/rpc/get_monster_nightmare_combos',
};

// ---------------- 参数解析 ----------------
function parseArgs(argv) {
  const opts = { ...DEFAULTS };
  const map = {
    '--only': 'only', '--input': 'input', '--monsters': 'monsters',
    '--out-dir': 'nightmareDir', '--images-dir': 'imagesDir',
    '--image-path': 'imagePathPrefix',
    '--period': 'period', '--limit': 'limit', '--min-picks': 'minPicks',
    '--delay': 'delay', '--image-delay': 'imageDelay',
    '--endpoint': 'endpoint', '--retries': 'retries',
    '--api-path': 'apiPath', '--wait-seconds': 'waitSeconds',
  };
  const numeric = new Set(['limit', 'minPicks', 'delay', 'imageDelay', 'retries', 'waitSeconds']);
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--overwrite') { opts.skipExisting = false; continue; }
    if (a === '--browse') { opts.browse = true; continue; }
    if (a === '--help' || a === '-h') { opts.help = true; continue; }
    if (map[a] && i + 1 < argv.length) {
      const k = map[a];
      const v = argv[++i];
      opts[k] = numeric.has(k) ? Number(v) : v;
    } else {
      console.error(`未知参数: ${a}`);
    }
  }
  if (!['all', 'nightmare', 'images'].includes(opts.only)) {
    console.error(`--only 只能是 all / nightmare / images，收到: ${opts.only}`);
    process.exit(1);
  }
  for (const k of ['input', 'monsters']) opts[k] = path.resolve(opts[k]);
  opts.nightmareDir = path.resolve(opts.nightmareDir);
  opts.imagesDir = path.resolve(opts.imagesDir);
  return opts;
}

// ---------------- 通用工具 ----------------
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const C = process.stdout.isTTY
  ? { dim: (s) => `\x1b[2m${s}\x1b[0m`, ok: (s) => `\x1b[32m${s}\x1b[0m`, warn: (s) => `\x1b[33m${s}\x1b[0m`, bad: (s) => `\x1b[31m${s}\x1b[0m` }
  : { dim: (s) => s, ok: (s) => s, warn: (s) => s, bad: (s) => s };

function fmtDuration(sec) {
  if (!Number.isFinite(sec) || sec < 0) return '--';
  sec = Math.round(sec);
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
  if (h) return `${h}h${String(m).padStart(2, '0')}m`;
  if (m) return `${m}m${String(s).padStart(2, '0')}s`;
  return `${s}s`;
}

function fmtBytes(n) {
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`;
  return `${(n / 1024 / 1024).toFixed(1)}MB`;
}

function timestamp() {
  const d = new Date();
  const p = (x) => String(x).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

class Progress {
  constructor(tag, total) {
    this.tag = tag;
    this.total = total;
    this.done = 0;
    this.ok = 0;
    this.failed = 0;
    this.skipped = 0;
    this.savedBytes = 0;
    this.start = Date.now();
    this.lastLineLen = 0;
    this.lastTick = 0;
  }

  // 每次处理完一条后调用。skipped=true 表示已存在而跳过
  tick(current, { ok = true, skipped = false, bytes = 0 } = {}) {
    this.done++;
    if (skipped) this.skipped++;
    else if (ok) this.ok++;
    else this.failed++;
    this.savedBytes += bytes;

    // 限频：同一秒内最多刷新一次终端，避免刷屏；但失败时立刻打印一行
    const now = Date.now();
    if (!ok && !skipped) this.printLine(current, false);
    else if (now - this.lastTick >= 1000 || this.done === this.total || this.done <= 3) {
      this.lastTick = now;
      this.printLine(current, true);
    }
  }

  printLine(current, inline) {
    const elapsed = (Date.now() - this.start) / 1000;
    const doneCount = this.ok + this.failed + this.skipped;
    const speed = doneCount > 0 ? elapsed / doneCount : 0;
    const remain = speed * (this.total - doneCount);
    const pct = ((this.done / this.total) * 100).toFixed(1);
    const barW = 24;
    const filled = Math.round((this.done / this.total) * barW);
    const bar = '█'.repeat(filled) + '░'.repeat(barW - filled);
    const line = [
      `[${this.tag}]`,
      `${bar} ${pct}%`,
      `${this.done}/${this.total}`,
      C.ok(`ok ${this.ok}`),
      this.failed ? C.bad(`fail ${this.failed}`) : null,
      this.skipped ? C.dim(`skip ${this.skipped}`) : null,
      `当前 ${current}`,
      `已用 ${fmtDuration(elapsed)}`,
      `剩约 ${fmtDuration(remain)}`,
      this.savedBytes ? `已存 ${fmtBytes(this.savedBytes)}` : null,
    ].filter(Boolean).join('  ');

    if (inline && process.stdout.isTTY) {
      const pad = Math.max(0, this.lastLineLen - line.length);
      process.stdout.write(`\r${line}${' '.repeat(pad)}`);
      this.lastLineLen = line.length;
    } else {
      if (this.lastLineLen && process.stdout.isTTY) process.stdout.write('\n');
      this.lastLineLen = 0;
      console.log(line);
    }
  }

  finish() {
    if (this.lastLineLen && process.stdout.isTTY) process.stdout.write('\n');
    const elapsed = (Date.now() - this.start) / 1000;
    console.log(
      `[${this.tag}] 结束：成功 ${this.ok}${this.skipped ? `，跳过 ${this.skipped}` : ''}` +
      `${this.failed ? `，失败 ${this.failed}` : ''}，总耗时 ${fmtDuration(elapsed)}`
    );
  }
}

// ---------------- CDP 最小客户端 ----------------
class CDP {
  constructor(wsUrl) {
    this.wsUrl = wsUrl;
    this.seq = 0;
    this.pending = new Map();
    this.ws = null;
  }

  connect() {
    return new Promise((resolve, reject) => {
      this.ws = new WebSocket(this.wsUrl, { perMessageDeflate: false, maxPayload: 256 * 1024 * 1024 });
      this.ws.on('open', () => resolve());
      this.ws.on('error', (err) => reject(err));
      this.ws.on('close', () => {
        for (const [, p] of this.pending) p.reject(new Error('CDP websocket closed'));
        this.pending.clear();
      });
      this.ws.on('message', (raw) => {
        let msg;
        try { msg = JSON.parse(raw.toString()); } catch { return; }
        if (msg.id && this.pending.has(msg.id)) {
          const p = this.pending.get(msg.id);
          this.pending.delete(msg.id);
          if (msg.error) p.reject(new Error(`${msg.error.message || 'CDP error'} ${msg.error.data || ''}`));
          else p.resolve(msg.result);
        }
      });
    });
  }

  send(method, params = {}, timeoutMs = 15000) {
    const id = ++this.seq;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
      setTimeout(() => {
        if (this.pending.has(id)) {
          this.pending.delete(id);
          reject(new Error(`CDP timeout: ${method}`));
        }
      }, timeoutMs);
    });
  }

  close() {
    try { this.ws && this.ws.close(); } catch {}
  }
}

async function httpJson(url, init) {
  const res = await fetch(url, init);
  const text = await res.text();
  if (!res.ok) throw new Error(`${res.status} ${res.statusText} @ ${url}: ${text.slice(0, 200)}`);
  return JSON.parse(text);
}

// ---------------- 数据读取 ----------------
function loadMonsterIds(file) {
  const data = JSON.parse(fs.readFileSync(file, 'utf8'));
  let rows = [];
  if (Array.isArray(data)) rows = data;
  else if (data && typeof data === 'object') {
    for (const k of ['data', 'result', 'rows', 'monsters', 'items']) {
      if (Array.isArray(data[k])) { rows = data[k]; break; }
    }
  }
  const ids = [];
  const seen = new Set();
  for (const r of rows) {
    const id = typeof r === 'number' || typeof r === 'string' ? Number(r) : Number(r && (r.monster_id ?? r.id));
    if (Number.isFinite(id) && !seen.has(id)) { seen.add(id); ids.push(id); }
  }
  return ids;
}

// monsters.json -> [{ id, image }]，image 为 image_filename
function loadMonsterImages(file) {
  const data = JSON.parse(fs.readFileSync(file, 'utf8'));
  let rows = [];
  if (Array.isArray(data)) rows = data;
  else if (data && typeof data === 'object') {
    for (const k of ['data', 'result', 'rows', 'monsters', 'items']) {
      if (Array.isArray(data[k])) { rows = data[k]; break; }
    }
  }
  const out = [];
  const seen = new Set();
  for (const r of rows) {
    const id = Number(r && (r.id ?? r.monster_id));
    const image = r && (r.image_filename || r.image || r.icon);
    if (Number.isFinite(id) && image && !seen.has(id)) { seen.add(id); out.push({ id, image }); }
  }
  return out;
}

function buildUrl(origin, apiPath, monsterId, opts) {
  const args = {
    p_monster_id: monsterId,
    p_limit: opts.limit,
    p_min_picks: opts.minPicks,
    p_period: opts.period,
  };
  // 与浏览器抓包一致：紧凑 JSON + URL 编码
  return `${origin}${apiPath}?__args=${encodeURIComponent(JSON.stringify(args))}`;
}

// ---------------- 页面内 fetch ----------------
// 文本方式：返回 {status, text}
async function fetchInPage(cdp, url) {
  await cdp.send('Runtime.enable');
  const expr = `(async () => {
    try {
      const r = await fetch(${JSON.stringify(url)}, { credentials: 'include', headers: { accept: '*/*' } });
      const t = await r.text();
      return JSON.stringify({ status: r.status, text: t });
    } catch (e) {
      return JSON.stringify({ status: 0, text: String(e && e.message || e) });
    }
  })()`;
  return evalInPage(cdp, expr);
}

// 二进制方式：返回 {status, contentType, bytes, base64}
async function fetchBinaryInPage(cdp, url) {
  const expr = `(async () => {
    const r = await fetch(${JSON.stringify(url)}, { credentials: 'include' });
    if (!r.ok) return JSON.stringify({ status: r.status, contentType: '', bytes: 0, base64: '' });
    const buf = new Uint8Array(await r.arrayBuffer());
    let bin = '';
    const CH = 0x8000;
    for (let i = 0; i < buf.length; i += CH) bin += String.fromCharCode.apply(null, buf.subarray(i, i + CH));
    return JSON.stringify({ status: r.status, contentType: r.headers.get('content-type') || '', bytes: buf.length, base64: btoa(bin) });
  })()`;
  return evalInPage(cdp, expr);
}

async function evalInPage(cdp, expr) {
  const res = await cdp.send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true }, 60000);
  if (res.exceptionDetails) {
    throw new Error(`page eval error: ${res.exceptionDetails.text || ''} ${JSON.stringify(res.exceptionDetails.exception || {})}`);
  }
  const value = res.result && res.result.value;
  if (typeof value !== 'string') throw new Error('unexpected page result: ' + JSON.stringify(res.result));
  return JSON.parse(value);
}

// 让标签页导航到 API 地址，等页面加载后取回 <pre> 里的 JSON 文本
async function navigateGetPage(cdp, url) {
  await cdp.send('Page.navigate', { url });
  const text = await waitForJsonText(cdp, 15000);
  if (text === null) {
    const body = await cdp.send('Runtime.evaluate', { expression: 'document.body ? document.body.innerText : ""', returnByValue: true });
    return { status: 0, text: body.result.value || '' };
  }
  return { status: 200, text };
}

// 反复导航直到拿到 JSON，期间允许 Vercel 挑战页面自动执行完成
async function navigateUntilJson(cdp, url, maxSeconds) {
  const deadline = Date.now() + maxSeconds * 1000;
  while (Date.now() < deadline) {
    const r = await navigateGetPage(cdp, url);
    try { JSON.parse(r.text); return r; } catch {}
    await sleep(3000);
  }
  return { status: 0, text: '等待 Vercel 验证超时' };
}

// 轮询页面，若当前文档是 JSON（Chrome 用 <pre> 渲染），返回其文本
async function waitForJsonText(cdp, timeoutMs) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const r = await cdp.send('Runtime.evaluate', {
      expression: `(() => {
        const ct = document.contentType || '';
        if (!/json/i.test(ct)) return null;
        return document.body ? document.body.innerText : null;
      })()`,
      returnByValue: true,
    });
    const v = r.result && r.result.value;
    if (typeof v === 'string' && v.trim()) return v;
    await sleep(250);
  }
  return null;
}

const isJsonText = (s) => { try { JSON.parse(s); return true; } catch { return false; } };

// ---------------- 浏览器准备 ----------------
async function connectBrowser(endpoint) {
  let version;
  try {
    version = await httpJson(`${endpoint}/json/version`);
  } catch (e) {
    console.error(C.bad(`无法连接 Chrome 调试端口 ${endpoint}`), e.message);
    console.error('请先启动带调试端口的 Chrome（建议独立 profile）：');
    console.error('  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" --remote-debugging-port=9222 --user-data-dir="/tmp/swlens-chrome" &');
    console.error('  首次打开后在这个窗口里登录 swlens，然后重跑本脚本。');
    process.exit(1);
  }
  console.log(`[${timestamp()}] 已接管 Chrome: ${version.Browser}`);
  return version;
}

async function openSwlensTab(endpoint) {
  const target = await httpJson(
    `${endpoint}/json/new?${encodeURIComponent(ORIGIN + '/webapp/rta-lens?page=monster')}`,
    { method: 'PUT' }
  );
  const cdp = new CDP(target.webSocketDebuggerUrl);
  await cdp.connect();
  console.log(`[${timestamp()}] 新标签页 ${target.id}，正在加载 swlens 页面...`);

  await cdp.send('Page.enable');
  await Promise.race([
    new Promise((resolve) => {
      const h = (raw) => {
        try {
          const m = JSON.parse(raw.toString());
          if (m.method === 'Page.loadEventFired') { cdp.ws.off('message', h); resolve(); }
        } catch {}
      };
      cdp.ws.on('message', h);
    }),
    sleep(30000),
  ]);
  const loc = await cdp.send('Runtime.evaluate', { expression: 'location.href', returnByValue: true });
  console.log(`[${timestamp()}] 页面地址: ${loc.result.value}`);
  return { cdp, target };
}

// ---------------- 阶段 1：nightmare 对局数据 ----------------
async function runNightmare(opts, cdp) {
  const ids = loadMonsterIds(opts.input);
  if (!ids.length) { console.error(C.bad(`输入文件里没有 monster_id: ${opts.input}`)); return { ok: 0, failed: 0, fatal: true }; }
  fs.mkdirSync(opts.nightmareDir, { recursive: true });
  console.log(`\n========== 阶段 1：nightmare 对局数据 ==========`);
  console.log(`[${timestamp()}] 读取 ${opts.input}`);
  console.log(`[${timestamp()}] 共 ${ids.length} 个 monster_id，输出目录 ${opts.nightmareDir}`);

  // 探测一次，判断是否被防护拦截；被拦截且带 --browse 则切到导航方式
  const probeUrl = buildUrl(ORIGIN, opts.apiPath, ids[0], opts);
  let probe = await fetchInPage(cdp, probeUrl);
  let mode = 'fetch';
  if (!isJsonText(probe.text) && opts.browse) {
    console.log(`[${timestamp()}] fetch 被拦截（HTTP ${probe.status}），改为浏览器导航方式，等待验证通过...`);
    mode = 'browse';
    probe = await navigateUntilJson(cdp, probeUrl, opts.waitSeconds);
  } else if (!isJsonText(probe.text)) {
    console.error(C.bad(`[${timestamp()}] 首个请求未返回 JSON（HTTP ${probe.status}）：`));
    console.error(probe.text.slice(0, 300));
    console.error('可能被 Vercel 防护拦截。加 --browse 可改用导航方式。');
    return { ok: 0, failed: 0, fatal: true };
  }
  console.log(`[${timestamp()}] 探测成功（HTTP ${probe.status}，方式 ${mode}），开始抓取`);
  const getResponse = mode === 'browse' ? (u) => navigateGetPage(cdp, u) : (u) => fetchInPage(cdp, u);

  const prog = new Progress('nightmare', ids.length);
  const failures = [];
  for (let i = 0; i < ids.length; i++) {
    const id = ids[i];
    const file = path.join(opts.nightmareDir, `nightmare_${id}.json`);
    if (opts.skipExisting && fs.existsSync(file) && fs.statSync(file).size > 0) {
      prog.tick(id, { skipped: true });
      continue;
    }
    const url = buildUrl(ORIGIN, opts.apiPath, id, opts);
    let saved = false;
    for (let attempt = 0; attempt <= opts.retries && !saved; attempt++) {
      try {
        const r = await getResponse(url);
        if (!isJsonText(r.text)) throw new Error(`HTTP ${r.status} 非 JSON（可能被防护拦截）`);
        const body = JSON.stringify(JSON.parse(r.text), null, 2);
        const tmp = file + '.tmp';
        fs.writeFileSync(tmp, body, 'utf8');
        fs.renameSync(tmp, file);
        saved = true;
        prog.tick(id, { ok: true, bytes: Buffer.byteLength(body) });
      } catch (e) {
        if (attempt === opts.retries) {
          failures.push({ id, error: e.message });
          prog.tick(id, { ok: false });
        } else {
          console.log(`[${timestamp()}] ${id} 请求失败（第 ${attempt + 1} 次）: ${e.message}`);
          await sleep(1000 * (attempt + 1));
        }
      }
    }
    if (opts.delay) await sleep(opts.delay);
  }
  prog.finish();
  if (failures.length) {
    const f = path.join(opts.nightmareDir, '_failures.json');
    fs.writeFileSync(f, JSON.stringify(failures, null, 2));
    console.log(`[${timestamp()}] 失败明细: ${f}`);
  }
  return { ok: prog.ok, failed: prog.failed, fatal: false };
}

// ---------------- 阶段 2：怪物图标 ----------------
async function runImages(opts, cdp) {
  const list = loadMonsterImages(opts.monsters);
  if (!list.length) { console.error(C.bad(`monsters 文件里没有可用的 id/image_filename: ${opts.monsters}`)); return { ok: 0, failed: 0, fatal: true }; }
  fs.mkdirSync(opts.imagesDir, { recursive: true });
  console.log(`\n========== 阶段 2：怪物图标 ==========`);
  console.log(`[${timestamp()}] 读取 ${opts.monsters}`);
  console.log(`[${timestamp()}] 共 ${list.length} 个 monster，输出目录 ${opts.imagesDir}`);

  const prog = new Progress('images', list.length);
  const failures = [];
  for (let i = 0; i < list.length; i++) {
    const { id, image } = list[i];
    const file = path.join(opts.imagesDir, `${id}.png`);
    if (opts.skipExisting && fs.existsSync(file) && fs.statSync(file).size > 0) {
      prog.tick(id, { skipped: true });
      continue;
    }
    const url = `${ORIGIN}${opts.imagePathPrefix}${image}`;
    let saved = false;
    for (let attempt = 0; attempt <= opts.retries && !saved; attempt++) {
      try {
        const r = await fetchBinaryInPage(cdp, url);
        if (r.status !== 200) throw new Error(`HTTP ${r.status}`);
        if (!/^image\//i.test(r.contentType)) throw new Error(`非图片响应 (${r.contentType})`);
        const buf = Buffer.from(r.base64, 'base64');
        const tmp = file + '.tmp';
        fs.writeFileSync(tmp, buf);
        fs.renameSync(tmp, file);
        saved = true;
        prog.tick(id, { ok: true, bytes: buf.length });
      } catch (e) {
        if (attempt === opts.retries) {
          failures.push({ id, image, url, error: e.message });
          prog.tick(id, { ok: false });
        } else {
          console.log(`[${timestamp()}] ${id} (${image}) 下载失败（第 ${attempt + 1} 次）: ${e.message}`);
          await sleep(1000 * (attempt + 1));
        }
      }
    }
    if (opts.imageDelay) await sleep(opts.imageDelay);
  }
  prog.finish();
  if (failures.length) {
    const f = path.join(opts.imagesDir, '_failures.json');
    fs.writeFileSync(f, JSON.stringify(failures, null, 2));
    console.log(`[${timestamp()}] 失败明细: ${f}`);
  }
  return { ok: prog.ok, failed: prog.failed, fatal: false };
}

// ---------------- 主流程 ----------------
async function main() {
  const opts = parseArgs(process.argv.slice(2));

  if (opts.help) {
    console.log('用法: node scripts/fetch_nightmare.js [--only all|nightmare|images] [选项]');
    console.log('  --only <all|nightmare|images>  跑哪个阶段（默认 all）');
    console.log('  --input <file>                 monster_id 来源，默认 get_top_monsters_by_stat.json');
    console.log('  --monsters <file>              图片来源，默认 monsters.json');
    console.log('  --out-dir <dir>                nightmare 输出目录，默认 nightmare');
    console.log('  --images-dir <dir>             图片输出目录，默认 images');
    console.log('  --period <sXX> --limit <n> --min-picks <n>   接口参数，默认 s39 / 20 / 3');
    console.log('  --delay <ms> --image-delay <ms>  请求间隔，默认 300 / 100');
    console.log('  --endpoint <url>               CDP 地址，默认 http://127.0.0.1:9222');
    console.log('  --retries <n>                  重试次数，默认 2');
    console.log('  --browse                       被拦截时改用导航方式');
    console.log('  --overwrite                    不跳过已有文件');
    return;
  }

  const startedAt = Date.now();
  console.log(`[${timestamp()}] 开始运行（阶段: ${opts.only}）`);
  await connectBrowser(opts.endpoint);
  const { cdp, target } = await openSwlensTab(opts.endpoint);

  let nRes = null, iRes = null;
  try {
    if (opts.only === 'all' || opts.only === 'nightmare') {
      if (!fs.existsSync(opts.input)) { console.error(C.bad(`找不到输入文件: ${opts.input}`)); process.exitCode = 1; }
      else nRes = await runNightmare(opts, cdp);
    }
    if ((opts.only === 'all' || opts.only === 'images') && !(nRes && nRes.fatal)) {
      if (!fs.existsSync(opts.monsters)) { console.error(C.bad(`找不到 monsters 文件: ${opts.monsters}`)); process.exitCode = 1; }
      else iRes = await runImages(opts, cdp);
    }
  } finally {
    const total = (Date.now() - startedAt) / 1000;
    console.log(`\n========== 汇总（总耗时 ${fmtDuration(total)}）==========`);
    if (nRes) console.log(`对局数据: 成功 ${nRes.ok}，失败 ${nRes.failed}  -> ${opts.nightmareDir}`);
    if (iRes) console.log(`图标图片: 成功 ${iRes.ok}，失败 ${iRes.failed}  -> ${opts.imagesDir}`);
    if ((nRes && nRes.failed) || (iRes && iRes.failed)) process.exitCode = 2;
    console.log(`标签页保持打开（id=${target.id}），可继续在浏览器中查看`);
    cdp.close();
  }
}

if (require.main === module) {
  main().catch((e) => { console.error(e); process.exit(1); });
} else {
  module.exports = { buildUrl, loadMonsterIds, loadMonsterImages, parseArgs };
}
