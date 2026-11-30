// herdr app の mod（../main.js）を、偽の herdr、gpui-kit、gpui-base の上で node で動かして確かめる（#465。PR #467 のレビューの推奨 1）。
//
// 使い方: node mod_test.mjs <main.js のパス> <一時ディレクトリ>
// 一時ディレクトリに main.js の写しと偽のモジュール（node_modules）を置いて読み込む。Go のテスト（internal/mux の
// TestHerdrAppModNode）が、make check の go test から呼ぶ。失敗した確かめがあれば、その名前と理由を出して 1 で終わる。
//
// 偽の herdr:
//   - 別のマシン m1 を 1 つ持つ（machines()）。このコンピューター（on が null）の exec は誤りにする（hc が無い Windows に当たる）
//   - exec は、行きと戻りにそれぞれ ONE_WAY_MS かかる（SSH 越しの hc を真似る）。hc の呼び出しは、行きの後に記録して処理する
//   - hc は、m1 の端末のラベルを持つ（ls --label、get、label。label は書いた後の端末を返す。kill は何もしない）
//   - sh -c の WAKE_SCRIPT（hc events を含む）は、依頼の印（vi-imitation.pending=1）を持つか持っていた端末のラベルが変わるまで待ち、
//     1 と変化の行（本物の hc events と同じ形）を返す。events が false なら 2 を返す（hc events が無い）
//   - run（herdr app の命令）は、名前ごとに決めた長さ（runDelay）を待って {} を返す
// 本体の側（依頼を書いて結果を読む）は、テストがラベルを直接書いて読む（hc の往復の長さをかけない）。

import { copyFile, mkdir, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const [mainPath, tmp] = process.argv.slice(2);
if (!mainPath || !tmp) {
  console.error("usage: node mod_test.mjs <main.js> <tmpdir>");
  process.exit(2);
}

const ONE_WAY_MS = 20;
const PENDING = "vi-imitation.pending";
const REQ = "vi-imitation.req.";
const RES = "vi-imitation.res.";
const CLAIM = "vi-imitation.claim.";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// H は、偽の herdr の状態である。偽のモジュールは globalThis.__herdr を読む。確かめごとに作り直す（reset）。
let H = null;

function reset(opts = {}) {
  if (H) {
    // 前の mod のタイマーを止め、前の世代の exec は返さない（前の mod の待ちと探索を止める）。
    for (const t of H.timers) clearInterval(t);
    H.alive = false;
  }
  H = globalThis.__herdr = {
    alive: true,
    start: Date.now(),
    calls: [],
    labels: new Map(),
    watchers: [],
    events: opts.events ?? true,
    traceOn: opts.traceOn ?? false,
    traceLines: [],
    runDelay: opts.runDelay ?? {},
    timers: [],
    panes: [
      { id: "p1", terminal: "m1/t1" },
      { id: "p2", terminal: "m1/t2" },
      { id: "p3", terminal: "m1/t3" },
    ],
    focused: { pane: "p1", terminal: "m1/t1", tab: "tab1" },
  };
  return H;
}

const now = () => Date.now() - H.start;

function labelsOf(term) {
  if (!H.labels.has(term)) H.labels.set(term, {});
  return H.labels.get(term);
}

// setLabels は、端末 term に kvs（"k=v"。値が空なら消す）を書き、変化を待つ係に知らせる。
function setLabels(term, kvs) {
  const before = { ...labelsOf(term) };
  const l = labelsOf(term);
  for (const kv of kvs) {
    const i = kv.indexOf("=");
    const k = kv.slice(0, i);
    const v = kv.slice(i + 1);
    if (v === "") delete l[k];
    else l[k] = v;
  }
  const after = { ...l };
  if (JSON.stringify(before) !== JSON.stringify(after) && (before[PENDING] === "1" || after[PENDING] === "1")) {
    const line = JSON.stringify({
      jsonrpc: "2.0",
      method: "event",
      params: { data: { labels: after }, seq: 1, terminal: term, type: "labels" },
    });
    const ws = H.watchers;
    H.watchers = [];
    for (const w of ws) w(`1\n${line}\n`);
  }
  return after;
}

function fakeHC(args) {
  switch (args[0]) {
    case "ls": {
      const i = args.indexOf("--label");
      const [k, v] = args[i + 1].split("=");
      const terminals = [...H.labels.entries()].filter(([, l]) => l[k] === v).map(([address]) => ({ address }));
      return JSON.stringify({ terminals });
    }
    case "get":
      return JSON.stringify({ address: args[1], labels: { ...labelsOf(args[1]) } });
    case "label":
      return JSON.stringify({ address: args[1], labels: setLabels(args[1], args.slice(2)) });
    case "kill":
      return "";
    default:
      throw new Error(`fake hc: ${args[0]}`);
  }
}

// exec は、偽の herdr の exec である。
async function exec(cmd, args, opts = {}) {
  const gen = H;
  const on = opts.on ?? null;
  await sleep(ONE_WAY_MS);
  if (!gen.alive) return new Promise(() => {});
  if (on == null) throw new Error("no hc on this computer");
  let stdout = "";
  if (cmd === "hc") {
    gen.calls.push({ t: now(), on, args });
    stdout = fakeHC(args);
  } else if (cmd === "sh") {
    const script = args[1];
    if (script.includes("hc events")) {
      gen.calls.push({ t: now(), on, args: ["events"] });
      if (!gen.events) {
        stdout = "2\n";
      } else {
        stdout = await new Promise((resolve) => gen.watchers.push(resolve));
        if (!gen.alive) return new Promise(() => {});
      }
    } else if (script.includes("herdr-app-mod.debug ] && echo 1")) {
      stdout = gen.traceOn ? "1\n" : "";
    } else if (script.includes("herdr-app-mod.log")) {
      gen.traceLines.push(...args.slice(3));
    }
  } else if (cmd === "sleep") {
    await sleep(Number(args[0]) * 1000);
  }
  await sleep(ONE_WAY_MS);
  if (!gen.alive) return new Promise(() => {});
  return { code: 0, stdout, stderr: "" };
}

async function run(name, args) {
  H.calls.push({ t: now(), on: "run", args: [name, args] });
  await sleep(H.runDelay[name] ?? 0);
  return {};
}

async function setup() {
  await mkdir(join(tmp, "node_modules", "herdr"), { recursive: true });
  await mkdir(join(tmp, "node_modules", "gpui-kit"), { recursive: true });
  await mkdir(join(tmp, "node_modules", "gpui-base"), { recursive: true });
  const pkg = (name) => JSON.stringify({ name, type: "module", main: "index.js" });
  await writeFile(join(tmp, "package.json"), JSON.stringify({ type: "module" }));
  await writeFile(join(tmp, "node_modules", "herdr", "package.json"), pkg("herdr"));
  await writeFile(join(tmp, "node_modules", "gpui-kit", "package.json"), pkg("gpui-kit"));
  await writeFile(join(tmp, "node_modules", "gpui-base", "package.json"), pkg("gpui-base"));
  const g = "globalThis.__herdrFns";
  await writeFile(
    join(tmp, "node_modules", "herdr", "index.js"),
    [
      "checking",
      "closeOverlay",
      "exec",
      "focused",
      "machines",
      "openOverlay",
      "panes",
      "props",
      "run",
      "theme",
      "window",
    ]
      .map((n) => `export const ${n} = (...a) => ${g}.${n}(...a);`)
      .join("\n"),
  );
  const chain = "const chain = () => new Proxy(() => {}, { get: () => chain, apply: () => chain() });";
  await writeFile(join(tmp, "node_modules", "gpui-kit", "index.js"), `${chain}\nexport class View {}\nexport const div = chain;\n`);
  await writeFile(join(tmp, "node_modules", "gpui-base", "index.js"), `${chain}\nexport const h_flex = chain;\n`);
  await copyFile(mainPath, join(tmp, "main.js"));
  globalThis.__herdrFns = {
    checking: () => false,
    closeOverlay: () => {},
    exec,
    focused: () => H.focused,
    machines: () => [{ name: "m1" }],
    openOverlay: async () => 1,
    panes: () => H.panes,
    props: () => ({}),
    run,
    theme: () => ({}),
    window: () => ({ width: 1000, height: 800 }),
  };
}

let generation = 0;

// start は、mod の新しい写し（モジュールも新しく読む）を、偽の cx で始める。
async function start() {
  generation++;
  const url = `${pathToFileURL(join(tmp, "main.js")).href}?g=${generation}`;
  const { default: Mod } = await import(url);
  const m = new Mod();
  const cx = {
    timer: {
      every(ms, f) {
        H.timers.push(setInterval(() => f(cx), ms));
      },
    },
    spawn(f) {
      Promise.resolve()
        .then(() => f(cx))
        .catch((e) => console.error("spawn:", e));
    },
    notify() {},
  };
  m.init({}, cx);
  return m;
}

// ask は、本体と同じく、端末 term に依頼を書き、印を付ける。書いた時刻を返す。
function ask(term, id, req) {
  setLabels(term, [`${REQ}${id}=${JSON.stringify({ id, ...req })}`, `${PENDING}=1`]);
  return now();
}

// waitReply は、端末 term の依頼 id の結果が書かれるまで待ち、結果を消して（本体と同じ）、書かれた時刻を返す。limit ms で null を返す。
async function waitReply(term, id, limit) {
  const deadline = Date.now() + limit;
  while (Date.now() < deadline) {
    const l = labelsOf(term);
    if (l[RES + id] !== undefined) {
      const t = now();
      setLabels(term, [`${RES}${id}=`]);
      return t;
    }
    await sleep(2);
  }
  return null;
}

function hcCalls(from, to, pred) {
  return H.calls.filter((c) => c.t >= from && c.t <= to && c.on === "m1" && pred(c.args));
}

const failures = [];
function check(name, ok, why) {
  if (ok) {
    console.log(`ok   ${name}`);
  } else {
    console.log(`FAIL ${name}: ${why}`);
    failures.push(name);
  }
}

// 1. 知らせのラベルで依頼を処理する間に、探索の hc ls と hc get を打たない（PR #467 のレビューの必須 1）。
//    依頼の処理（focus の pane.focus）を 200 ms にして、50 ms の刻みの探索が並べば必ず挟まるようにする。
async function caseNoScanWhileWoken() {
  reset({ runDelay: { "pane.focus": 200 } });
  await start();
  await sleep(300); // 最初の探索を終え、待ちを始める。静かな間の探索は 2 秒ごと
  const t0 = ask("t1", "a1", { op: "focus", terminal: "t3" });
  const t1 = await waitReply("t1", "a1", 3000);
  check("wake: 結果が返る", t1 !== null, "3 秒待っても結果が無い");
  if (t1 === null) return;
  const scans = hcCalls(t0, t1, (a) => a[0] === "ls" || a[0] === "get");
  check(
    "wake: 引き受けから結果までに hc ls と hc get を打たない",
    scans.length === 0,
    `打った: ${JSON.stringify(scans)}`,
  );
  const labels = hcCalls(t0, t1, (a) => a[0] === "label");
  check("wake: hc label は引き受けと結果の 2 回", labels.length === 2, `${labels.length} 回: ${JSON.stringify(labels)}`);
  await sleep(100);
  const left = labelsOf("t1");
  check("wake: 終わった後に印とラベルが残らない", Object.keys(left).length === 0, JSON.stringify(left));
}

// 2. 依頼を処理している間に同じ端末へ書かれた次の依頼を、印を消して見落とさない（PR #467 のレビューの必須 2）。
//    本体の付け直し（1 秒ごと）は真似ないので、見落とせば結果は返らない。
async function caseNextRequestWhileServing() {
  reset({ runDelay: { "pane.focus": 400 } });
  await start();
  await sleep(300);
  ask("t1", "a1", { op: "focus", terminal: "t3" });
  await sleep(200); // a1 の pane.focus の途中
  const tb = ask("t1", "b1", { op: "hello" });
  const ta = await waitReply("t1", "a1", 3000);
  check("next: 前の依頼の結果が返る", ta !== null, "3 秒待っても結果が無い");
  const rb = await waitReply("t1", "b1", 1500);
  check("next: 処理の間に書いた依頼の結果が返る", rb !== null, "1.5 秒待っても結果が無い（印が消えて見落とした）");
  // 前の依頼の残り（約 200 ms と結果の書き込み）と、次の依頼の引き受けと結果の 2 往復。本体の付け直しの 1 秒より短い。
  if (rb !== null) check("next: 処理の間に書いた依頼は前の結果の後すぐ返る", rb - tb < 900, `${rb - tb} ms`);
  await sleep(100);
  const left = labelsOf("t1");
  check("next: 終わった後に印とラベルが残らない", Object.keys(left).length === 0, JSON.stringify(left));
}

// 3. 処理の間に書かれた次の依頼をほかの mod が引き受けていたら、印を付け直す（本体の付け直しを待たずに、探索と知らせに見えるように）。
async function caseRemarkForOthers() {
  reset({ runDelay: { "pane.focus": 400 } });
  await start();
  await sleep(300);
  ask("t1", "a1", { op: "focus", terminal: "t3" });
  await sleep(200);
  setLabels("t1", [`${REQ}b1=${JSON.stringify({ id: "b1", op: "hello" })}`, `${CLAIM}b1=other`]);
  const ta = await waitReply("t1", "a1", 3000);
  check("remark: 前の依頼の結果が返る", ta !== null, "3 秒待っても結果が無い");
  await sleep(150);
  const l = labelsOf("t1");
  check("remark: 残った依頼の印を付け直す", l[PENDING] === "1", JSON.stringify(l));
  check("remark: ほかの mod が引き受けた依頼に手を出さない", l[RES + "b1"] === undefined, JSON.stringify(l));
}

// 4. 記録の行に、並んで動いた別の依頼の番号と端末が付かない（PR #467 のレビューの推奨 3）。
//    t2 の依頼を知らせで処理している間（pane.focus に 800 ms）に、t1 にも同じ長さの依頼を書く。
//    探索が t1 の依頼を並べて処理すると、t2 の依頼の結果を書く行が t1 の依頼の文脈で記録される。
async function caseTraceContext() {
  reset({ traceOn: true, runDelay: { "pane.focus": 800 } });
  await start();
  await sleep(300);
  ask("t2", "a2", { op: "focus", terminal: "t3" });
  await sleep(100);
  ask("t1", "b1", { op: "focus", terminal: "t3" });
  const ra = await waitReply("t2", "a2", 4000);
  const rb = await waitReply("t1", "b1", 4000);
  check("trace: 両方の結果が返る", ra !== null && rb !== null, `a2 ${ra}、b1 ${rb}`);
  await sleep(200);
  const bad = [];
  for (const s of H.traceLines) {
    const line = JSON.parse(s);
    if (line.kind !== "hc" || line.name !== "label" || !Array.isArray(line.args)) continue;
    const address = line.args[1];
    if (line.from !== address) bad.push(`from ${line.from} の行の端末が ${address}`);
    for (const kv of line.args.slice(2)) {
      for (const p of [RES, CLAIM]) {
        if (kv.startsWith(p) && kv.slice(p.length).split("=")[0] !== line.id && line.id !== null) {
          bad.push(`id ${line.id} の行が ${kv.split("=")[0]} を書く`);
        }
      }
    }
  }
  check("trace: hc label の行の端末と依頼の番号が、行の文脈と合う", H.traceLines.length > 0 && bad.length === 0, bad.join("; ") || "記録が無い");
}

// 5. 知らせを使えない（hc events が無い）ときは、定期の探索（hc ls と hc get）で依頼を拾う。
async function caseScanFallback() {
  reset({ events: false });
  await start();
  await sleep(300);
  const t0 = ask("t1", "a1", { op: "hello" });
  const t1 = await waitReply("t1", "a1", 3500);
  check("scan: 知らせが無くても探索で結果が返る", t1 !== null, "3.5 秒待っても結果が無い");
  if (t1 === null) return;
  check("scan: hc ls で探す", hcCalls(t0, t1, (a) => a[0] === "ls").length > 0, "hc ls を打っていない");
}

await setup();
for (const c of [caseNoScanWhileWoken, caseNextRequestWhileServing, caseRemarkForOthers, caseTraceContext, caseScanFallback]) {
  try {
    await c();
  } catch (e) {
    check(c.name, false, e?.stack ?? String(e));
  }
}
reset();
H.alive = false;
if (failures.length > 0) {
  console.log(`${failures.length} 件の確かめが失敗した`);
  process.exit(1);
}
process.exit(0);
