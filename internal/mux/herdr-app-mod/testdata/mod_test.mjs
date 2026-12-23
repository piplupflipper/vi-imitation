// herdr app の mod（../main.js）を、偽の herdr、gpui-kit、gpui-base の上で node で動かして確かめる（#465。PR #467 のレビューの推奨 1）。
//
// 使い方: node mod_test.mjs <main.js のパス> <一時ディレクトリ> [--list | --case <確かめの名前>]
// 一時ディレクトリに main.js の写しと偽のモジュール（node_modules）を置いて読み込む。Go のテスト（internal/mux の
// TestHerdrAppModNode）が、make check の go test から、確かめごとに別の一時ディレクトリで並べて呼ぶ（CASES）。
// 失敗した確かめがあれば、その名前と理由を出して 1 で終わる。
//
// 偽の herdr:
//   - 別のマシン m1 を 1 つ持つ（machines()）。このコンピューター（on が null）の exec は誤りにする（hc が無い Windows に当たる）。
//     localMs を与えたときだけ、このコンピューターの hc は依頼の無い一覧を返す
//   - exec は、行きと戻りにそれぞれ ONE_WAY_MS かかる（SSH 越しの hc を真似る）。hc の呼び出しは、行きの後に記録して処理する。
//     記録の t は行きの後の時刻、start は exec が呼ばれた時刻である。hcMs を与えると、hc は行きの後に hcMs かけて処理し、
//     処理の終わりの様子で答える（ls は終わりのときのラベルで探し、label は終わりのときに書く。#469）。labelMs は、端末ごとに hc label に足す長さである
//   - sh -c の記録の書き出し（herdr-app-mod.log への追記）は、traceMs だけ余計にかかり、calls に args が ["trace-write"] として記録される
//   - hc は、m1 の端末のラベルを持つ（ls --label、get、label。label は書いた後の端末を返す。kill は何もしない）
//   - sh -c の WAKE_SCRIPT（hc events を含む）は、依頼の印（vi-imitation.pending=1）を持つか持っていた端末のラベルが変わるまで待ち、
//     1 と変化の行（本物の hc events と同じ形）を返す。events が false なら 2 を返す（hc events が無い）
//   - run（herdr app の命令）は、名前ごとに決めた長さ（runDelay）を待って {} を返す。runImpl に偽物があれば、その戻り値を返す
//     focusLag を与えると、pane.focus は focusLag ms 後に focused() をそのペインへ移す（#589）。noPaneIds なら panes() の項目に id が無い
//   - openOverlay と closeOverlay は、呼ばれた時刻と引数を hc の呼び出しと同じ列（calls）に、on を "overlay" として記録する
//   - gone の端末への hc label は、端末が無いものとして 1 で終わる
//   - 2 台の PC の herdr app から同じマシンにつないだ場面（#793）では、2 台目の mod を一時ディレクトリの b/ に別のモジュールとして置き、
//     b/ の偽の herdr（__herdrFnsB）を読ませる。ラベルとペインは 1 台目と共有し、hc、run、openOverlay の記録の side が "b" になる
//     （1 台目は "a"）。sideMs で、台ごとの hcMs を決める。hc label の記録の after は、その呼び出しが返したラベルである
// 本体の側（依頼を書いて結果を読む）は、テストがラベルを直接書いて読む（hc の往復の長さをかけない）。

import { copyFile, mkdir, readFile, writeFile } from "node:fs/promises";
import { execFileSync } from "node:child_process";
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
    // firstLine は、hc events の最初の行（今の様子）の形である（#476。firstLineOf。本物の形は確かめていない）。
    firstLine: opts.firstLine ?? "labels",
    // shWake は、先回りの待ちの行の判定を、WAKE_SCRIPT の sh の関数で決めることを表す（waitEvents）。
    shWake: opts.shWake ?? false,
    traceOn: opts.traceOn ?? false,
    traceLines: [],
    runDelay: opts.runDelay ?? {},
    // runImpl は、herdr app の命令の名前ごとの偽物（引数を受けて戻り値を返す）である。無い命令は {} を返す（#570）。
    runImpl: opts.runImpl ?? {},
    hcMs: opts.hcMs ?? 0,
    // localMs は、0 でなければ、このコンピューター（on が null）の hc がかかる長さである（#468。0 なら hc が無いものとして誤りにする）。
    localMs: opts.localMs ?? 0,
    traceMs: opts.traceMs ?? 0,
    // checkMs は、記録の目印を確かめる sh（探索の始めの refreshTrace）に余計にかかる長さである（#479。最初の探索を遅らせる）。
    checkMs: opts.checkMs ?? 0,
    // inflight は、返っていない exec の数である（知らせを待つ sh を除く）。mod は、テストが静かになるのを待つ settle のために置く。
    inflight: 0,
    mod: null,
    // labelMs は、端末ごとの、hc label に余計にかかる長さである。
    labelMs: opts.labelMs ?? {},
    // eventDelay は、ラベルの変化から、待つ係（hc events の sh）がその変化の行を受け取るまでの長さである。
    // 受け取るラベルは、変化したときのものである（PR #470 のレビューの推奨 2）。
    eventDelay: opts.eventDelay ?? 0,
    // replies は、依頼の番号ごとの、結果が初めて書かれた時刻である。bodies は、waitReply が読んだ結果（JSON を解いたもの）である。
    replies: new Map(),
    bodies: new Map(),
    // gone は、無い端末の番地である（hc label が誤りになる）。overlays は、開いている窓の番号である。
    gone: new Set(opts.gone ?? []),
    // window は、window() の偽物である（#473。大きさを返す、返さない、投げる）。sizes は、端末ごとの桁と行 { cols, rows } で、
    // hc label と hc get が端末の JSON に入れて返す（本物の hc と同じ。無ければ入れない）。
    window: opts.window ?? (() => ({ width: 1000, height: 800 })),
    sizes: new Map(Object.entries(opts.sizes ?? {})),
    // labelMax は、0 でなければ、hc label の引数の 1 つがこの長さを超えると誤りにする（#473）。
    labelMax: opts.labelMax ?? 0,
    // cellPx は、本当の 1 桁と 1 行の画素と、窓の中の余白 { w, h, padW, padH }、herdr app が窓を切り詰める大きさ { maxW, maxH }（無ければ
    // 切り詰めない）である（#473）。与えると、openOverlay で窓に出した端末の桁と行（sizes）を、窓の画素から帯（26 px）と余白を引いて
    // 1 桁と 1 行で割った値（切り捨て）にする。
    cellPx: opts.cellPx ?? null,
    // layout と settings は、layout() と settings() の偽物である（#477）。既定の layout() は null を返す（窓の置き場所を決めず、at を渡さない）。
    layout: opts.layout ?? (() => null),
    settings: opts.settings ?? (() => ({ zoom: 1 })),
    // sizeCbs は、mod の帯の根の要素に付いた on_size_change の関数である（bandSize が呼ぶ）。
    sizeCbs: [],
    // drawn は、要素の鎖で呼ばれた関数の名前と引数 [名前, 引数の配列] の列である（#619。帯が文字と背景を描かないことを見る）。
    drawn: [],
    // spaces は、spaces() の偽物である（#498。窓を開いたタブが閉じられたかを mod が見る）。
    spaces: opts.spaces ?? (() => [{ tabs: [{ id: "tab1" }, { id: "tab2" }] }]),
    // bands は、開いている窓の上の帯の mod の写し（窓の番号から写しへ）である（#498）。openOverlay は、spec の帯の props で mod の写しを作り、
    // closeOverlay は、本物の herdr app と同じく（AGENTS.md の Cleanup。overlay が消えると close が呼ばれる）その写しの close を呼ぶ。
    // propsNow は、写しを作る間だけ props() が返す値である。bandCloses は、呼んだ close の数である。
    bands: new Map(),
    // allBands は、作った帯の写しのすべて（閉じた窓のものを含む）である（遅れて届く close を確かめが呼ぶ）。
    allBands: new Map(),
    propsNow: null,
    bandCloses: 0,
    // openFail は、真なら openOverlay が投げる（#498。出し直しが投げる場面）。openMs は、openOverlay が戻るまでの長さである。
    openFail: false,
    openMs: 0,
    openStarted: 0,
    overlays: new Set(),
    nextOverlay: 1,
    chain: null,
    timers: [],
    panes: [
      { id: "p1", terminal: "m1/t1" },
      { id: "p2", terminal: "m1/t2" },
      { id: "p3", terminal: "m1/t3" },
    ],
    focused: { pane: "p1", terminal: "m1/t1", tab: "tab1" },
    // noPaneIds は、真なら panes() の項目から id を外す（#589。2026-11-27 のオーナーの記録の本物の panes() と同じく、mod が pane.focus
    // {terminal} と focused() でペインを引く）。
    noPaneIds: opts.noPaneIds ?? false,
    // focusLag は、null でなければ、pane.focus（{terminal} か {pane}）でフォーカスを移す長さである（#589）。pane.focus はすぐ返り、
    // focused() は focusLag ms 後にそのペインと端末へ変わる（本物の herdr app で、pane.focus の直後の focused() がまだ前の端末を返した
    // 遅れを真似る）。null なら、今までどおり pane.focus は focused() を変えない。
    focusLag: opts.focusLag ?? null,
    // sideMs は、台（"a" と "b"）ごとの hcMs である（#793）。無い台は hcMs を使う。
    sideMs: opts.sideMs ?? {},
    // labelLag は、hc label がラベルを書いてから、返すラベルを読むまでの長さを、引数と台から決める関数である（#793）。0 でなければ、その間に
    // ほかの mod が書いたラベルも返る。herdr-core v0.1.22 のソースでは起きない見込みで（main.js の claim）、hc の実装が変わった場合に当たる。
    labelLag: opts.labelLag ?? (() => 0),
    // labelFail は、hc label がラベルを書いた後に応答だけを失って 1 で終わるかを、引数と台から決める関数である（#793）。
    labelFail: opts.labelFail ?? (() => false),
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
  // 絞らない形（firstLine が unfiltered で始まる）は、どの端末の変化も知らせる。
  const unfiltered = H.firstLine.startsWith("unfiltered");
  if (JSON.stringify(before) !== JSON.stringify(after) && (unfiltered || before[PENDING] === "1" || after[PENDING] === "1")) {
    const line = JSON.stringify({
      jsonrpc: "2.0",
      method: "event",
      params: { data: { labels: after }, seq: 1, terminal: term, type: "labels" },
    });
    const ws = H.watchers;
    H.watchers = [];
    const deliver = () => {
      for (const w of ws) {
        if (!w.change(line)) H.watchers.push(w);
      }
    };
    if (H.eventDelay > 0) setTimeout(deliver, H.eventDelay);
    else deliver();
  }
  return after;
}

// jsFresh は、WAKE_SCRIPT の fresh と同じ規則（行がラベルを持たないか、同じ番号の引き受けの印の無い依頼を持つ。own の番号は数えない）を
// JavaScript で写したものである（#476）。
function jsFresh(line, own = []) {
  if (!line.includes('"labels":')) return true;
  return line
    .split(`"${REQ}`)
    .slice(1)
    .map((s) => s.slice(0, s.indexOf('"')))
    .some((id) => !own.includes(id) && !line.includes(`"${CLAIM}${id}"`));
}

// shFunctions は、WAKE_SCRIPT script から、先回りの待ちの sh の関数の定義（最初の関数から own="$3" の前まで）を取り出す（#476）。
// 関数が無ければ（先回りの待ちの無い版）空を返す。
function shFunctions(script) {
  const s = String(script);
  const starts = ["cnt() {", "fresh() {"].map((f) => s.indexOf(f)).filter((i) => i >= 0);
  const end = s.indexOf(`own="$3";`);
  if (starts.length === 0 || end < 0) return "";
  return s.slice(Math.min(...starts), end);
}

// shCall は、関数の定義 fns の後で body を /bin/sh で動かし、0 で終わったかを返す。$1 は line、own は処理している依頼の番号の列である。
function shCall(fns, body, line, own) {
  if (!fns) return false;
  try {
    execFileSync("/bin/sh", ["-c", `${fns} own="$2"; ${body}`, "sh", line, own.join(" ")], { stdio: "ignore" });
    return true;
  } catch {
    return false;
  }
}

// firstLineOf は、hc events の最初の行（今の様子）を、偽の herdr の firstLine の形で返す（#476）。none なら null（最初の行を出さない）。
//   labels: 依頼の印の付いた端末だけを、ラベル付きで（muxtest の偽の hc と同じ形。本物の形は確かめていない）
//   nolabels: 依頼の印の付いた端末だけを、番地だけで
//   unfiltered: すべての端末を、ラベル付きで（--label で絞らない形）
//   unfiltered-nolabels: すべての端末を、番地だけで
function firstLineOf(gen) {
  if (gen.firstLine === "none") return null;
  const all = gen.firstLine.startsWith("unfiltered");
  const withLabels = !gen.firstLine.endsWith("nolabels");
  const terminals = [...gen.labels.entries()]
    .filter(([, l]) => all || l[PENDING] === "1")
    .map(([address, l]) => (withLabels ? { address, labels: { ...l } } : { address }));
  return JSON.stringify({ channel: null, seq: 0, terminals });
}

// waitEvents は、WAKE_SCRIPT の 1 回を真似る（#476）。mode は $2 である（"2" は先回りの待ち、"1" は PR #484 の 1 回目の版の今の様子の待ち、
// ほかは今までの待ち）。返す値は WAKE_SCRIPT の標準出力である。
// gen.shWake なら、先回りの待ちの行の判定（fresh と shape）を、渡された WAKE_SCRIPT の sh の関数を /bin/sh で動かして決める（script）。
// 偽の herdr に判定を写すだけでは、main.js の判定を変えても確かめが変わらず、直す前の版で落ちる確かめにならない（PR #484 の再レビュー）。
// /bin/sh を同期で動かすと偽の herdr の時計が止まるので、先回りの待ちを確かめる場面（claimAfterResult）でだけ使い、ほかは写した判定
// （jsFresh。sh の fresh と同じ規則）で決める。
function waitEvents(gen, mode, own, script) {
  let first = firstLineOf(gen);
  const shFns = gen.shWake ? shFunctions(script) : "";
  const fresh = (line) => (gen.shWake ? shCall(shFns, `fresh "$1"`, line, own) : jsFresh(line, own));
  // 関数の無い版（PR #484 の 1 回目の版の $2=1）は、その版の sh の case と同じく、"terminals":[] かどうかだけを見る。
  const shape = (a) =>
    !shFns
      ? /"terminals": ?\[\]/.test(a)
        ? "e"
        : /"terminals":.*"labels":/.test(a) || mode !== "2"
          ? "l"
          : "u"
      : shCall(shFns, `shape "$1"; [ "$k" = e ]`, a, own)
        ? "e"
        : shCall(shFns, `shape "$1"; [ "$k" = l ]`, a, own)
          ? "l"
          : "u";
  if (first !== null) {
    if (mode === "2" && shape(first) === "u") return Promise.resolve(`4\n\n${first}\n`);
    if (mode === "2" && shape(first) === "l" && fresh(first)) return Promise.resolve(`3\n${first}\n${first}\n`);
    if (mode === "1" && shape(first) !== "e") return Promise.resolve(`1\n${first}\n`);
  }
  return new Promise((resolve) => {
    gen.watchers.push({
      // change は、変化の行 line を受け、待ちを終えたら true を返す。最初の行が無い形では、最初の変化の行を最初の行として読む。
      change(line) {
        if (first === null) {
          first = line;
          if (mode === "2") {
            resolve(`4\n\n${first}\n`);
            return true;
          }
          if (mode === "1") {
            resolve(`1\n${first}\n`);
            return true;
          }
          return false;
        }
        if (mode === "2" && !fresh(line)) return false;
        resolve(mode === "2" ? `1\n${line}\n${first}\n` : `1\n${line}\n`);
        return true;
      },
    });
  });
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
      return JSON.stringify({ address: args[1], ...H.sizes.get(args[1]), labels: { ...labelsOf(args[1]) } });
    case "label": {
      let after = setLabels(args[1], args.slice(2));
      for (const k of Object.keys(after)) {
        if (k.startsWith(RES) && !H.replies.has(k.slice(RES.length))) H.replies.set(k.slice(RES.length), now());
      }
      // chain は、結果が書かれたら同じ hc label の中で次の依頼を書く本体を真似る（結果を読んですぐ次を頼み続ける本体）。
      const c = H.chain;
      if (c && c.term === args[1] && c.next <= c.last && args.some((a) => a.startsWith(RES))) {
        const id = `${c.prefix}${c.next++}`;
        after = setLabels(args[1], [`${REQ}${id}=${JSON.stringify({ id, op: "hello" })}`, `${PENDING}=1`]);
      }
      return JSON.stringify({ address: args[1], ...H.sizes.get(args[1]), labels: after });
    }
    case "kill":
      return "";
    default:
      throw new Error(`fake hc: ${args[0]}`);
  }
}

// exec は、偽の herdr の exec である。返っていない呼び出しを inflight に数える（知らせを待つ sh は数えない）。side は呼んだ台である（#793）。
async function exec(cmd, args, opts = {}, side = "a") {
  const gen = H;
  if (cmd === "sh" && String(args[1]).includes("hc events")) return execOne(gen, cmd, args, opts, side);
  gen.inflight++;
  try {
    return await execOne(gen, cmd, args, opts, side);
  } finally {
    gen.inflight--;
  }
}

async function execOne(gen, cmd, args, opts, side) {
  const hcMs = gen.sideMs[side] ?? gen.hcMs;
  const on = opts.on ?? null;
  const start = now();
  await sleep(ONE_WAY_MS);
  if (!gen.alive) return new Promise(() => {});
  if (on == null) {
    // localMs を与えると、このコンピューターの hc も localMs かけて答える（依頼は無い。#468。このコンピューターの hc ls が探索に挟まる場面）。
    if (cmd === "hc" && gen.localMs > 0) {
      gen.calls.push({ t: now(), start, on: "local", args });
      await sleep(gen.localMs);
      await sleep(ONE_WAY_MS);
      if (!gen.alive) return new Promise(() => {});
      return { code: 0, stdout: args[0] === "ls" ? JSON.stringify({ terminals: [] }) : "{}", stderr: "" };
    }
    throw new Error("no hc on this computer");
  }
  let stdout = "";
  if (cmd === "hc") {
    const call = { t: now(), start, on, args, side };
    gen.calls.push(call);
    const ms = hcMs + (args[0] === "label" ? (gen.labelMs[args[1]] ?? 0) : 0);
    if (ms > 0) await sleep(ms);
    if (!gen.alive) return new Promise(() => {});
    if (args[0] === "label" && gen.labelMax > 0 && args.some((a) => a.length > gen.labelMax)) {
      // ラベルの値が長すぎて書けない hc を真似る（#473。本物の上限は分からない）。
      await sleep(ONE_WAY_MS);
      return { code: 1, stdout: "", stderr: "label too long" };
    }
    if (args[0] === "label" && gen.gone.has(args[1])) {
      await sleep(ONE_WAY_MS);
      return { code: 1, stdout: "", stderr: `no terminal "${args[1]}"` };
    }
    stdout = fakeHC(args);
    if (args[0] === "label") {
      if (gen.labelFail(args, side)) {
        call.failed = now();
        await sleep(ONE_WAY_MS);
        return { code: 1, stdout: "", stderr: "fake hc: the operation may already have completed" };
      }
      const lag = gen.labelLag(args, side);
      if (lag > 0) {
        await sleep(lag);
        if (!gen.alive) return new Promise(() => {});
        stdout = JSON.stringify({ ...JSON.parse(stdout), labels: labelsOf(args[1]) });
      }
      call.after = JSON.parse(stdout).labels;
    }
  } else if (cmd === "sh") {
    const script = args[1];
    if (script.includes("hc events")) {
      gen.calls.push({ t: now(), on, args: ["events"], mode: args[4] ?? null });
      if (!gen.events) {
        stdout = "2\n";
      } else {
        // hc events も hc の 1 回なので、ほかの hc と同じく hcMs かけてから今の様子を出し、変化を待ち始める（PR #484 のレビューの推奨 1）。
        if (hcMs > 0) await sleep(hcMs);
        if (!gen.alive) return new Promise(() => {});
        stdout = await waitEvents(gen, args[4], String(args[5] ?? "").split(" ").filter(Boolean), args[1]);
        if (!gen.alive) return new Promise(() => {});
      }
    } else if (script.includes("herdr-app-mod.debug ] && echo 1")) {
      if (gen.checkMs > 0) await sleep(gen.checkMs);
      stdout = gen.traceOn ? "1\n" : "";
    } else if (script.includes("herdr-app-mod.log")) {
      gen.calls.push({ t: now(), start, on, args: ["trace-write"] });
      if (gen.traceMs > 0) await sleep(gen.traceMs);
      gen.traceLines.push(...args.slice(3));
    }
  } else if (cmd === "sleep") {
    await sleep(Number(args[0]) * 1000);
  }
  await sleep(ONE_WAY_MS);
  if (!gen.alive) return new Promise(() => {});
  return { code: 0, stdout, stderr: "" };
}

async function run(name, args, side = "a") {
  H.calls.push({ t: now(), on: "run", args: [name, args], side });
  if (name === "pane.focus" && H.focusLag !== null) moveFocusLater(args);
  await sleep(H.runDelay[name] ?? 0);
  // runImpl に名前があれば、その戻り値を返す（#570。pane.split、pane.swap、pane.resize でペインの大きさを真似る。splitScene）。
  const f = H.runImpl[name];
  return f ? f(args) : {};
}

// moveFocusLater は、pane.focus の引数 args（{terminal} か {pane}）のペインへ、focusLag ms 後に focused() を移す（#589）。
// そのペインが無ければ動かさない。
function moveFocusLater(args) {
  const gen = H;
  const p = gen.panes.find((x) => (args?.terminal !== undefined ? x.terminal === args.terminal : x.id === args?.pane));
  if (!p) return;
  setTimeout(() => {
    if (gen.alive) gen.focused = { pane: p.id, terminal: p.terminal, tab: gen.focused?.tab ?? "tab1" };
  }, gen.focusLag);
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
      "layout",
      "machines",
      "openOverlay",
      "panes",
      "props",
      "run",
      "settings",
      "spaces",
      "theme",
      "window",
    ]
      .map((n) => `export const ${n} = (...a) => ${g}.${n}(...a);`)
      .join("\n"),
  );
  // 要素の鎖。on_size_change に渡された関数は、偽の herdr の sizeCbs に積む（#477。bandSize が呼ぶ）。
  // 呼ばれた関数の名前と引数は、偽の herdr の drawn に積む（#619。bandDrawn が読む）。
  const chain =
    "const chain = () => new Proxy(() => {}, { get: (_t, k) => (...a) => { const h = globalThis.__herdr; if (typeof k === 'string') h.drawn.push([k, a]); if (k === 'on_size_change') h.sizeCbs.push(a[0]); return chain(); }, apply: () => chain() });";
  await writeFile(join(tmp, "node_modules", "gpui-kit", "index.js"), `${chain}\nexport class View {}\nexport const div = chain;\n`);
  await writeFile(join(tmp, "node_modules", "gpui-base", "index.js"), `${chain}\nexport const h_flex = chain;\n`);
  await copyFile(mainPath, join(tmp, "main.js"));
  // popup_show を知らない mod（#459 より前の mod）の写し。hello の ops と、依頼の処理の分岐から popup_show を外す。
  const src = await readFile(mainPath, "utf8");
  const old = src
    .replace(`"popup", "popup_show", "popup_close"`, `"popup", "popup_close"`)
    .replace(/\n {6}case "popup_show":\n {8}return await showPopup\(on, address, req(, cur)?\);/, "");
  if (old === src || old.includes(`case "popup_show"`) || old.includes(`"popup_show", "popup_close"`)) {
    throw new Error("main.js から popup_show を外せない（形が変わった）");
  }
  await writeFile(join(tmp, "main_old.js"), old);
  // 比べる基準の mod（#476）。環境変数 MOD_TEST_BASE があればそのファイル（main の main.js など）、無ければ先回りの待ちを使わない写し
  // （wakeLoop の ahead を false にしたもの。待ちを掛け直して処理の後に探索を起こす、#476 より前と同じ動き）。
  if (process.env.MOD_TEST_BASE) {
    await copyFile(process.env.MOD_TEST_BASE, join(tmp, "main_base.js"));
  } else {
    const base = src.replace("let ahead = true;", "let ahead = false;");
    if (base === src) throw new Error("main.js の先回りの待ちを外せない（形が変わった）");
    await writeFile(join(tmp, "main_base.js"), base);
  }
  globalThis.__herdrFns = {
    checking: () => false,
    closeOverlay: (id) => {
      H.calls.push({ t: now(), on: "overlay", args: ["closeOverlay", id] });
      H.overlays.delete(id);
      // 窓の上の帯の写しの close は、閉じた後に（待たずに）呼ぶ。
      const band = H.bands.get(id);
      if (band) {
        H.bands.delete(id);
        const gen = H;
        Promise.resolve().then(() => {
          if (!gen.alive) return;
          gen.bandCloses++;
          return band.close({});
        });
      }
    },
    exec,
    focused: () => H.focused,
    machines: () => [{ name: "m1" }],
    openOverlay: async (spec) => {
      const gen = H;
      gen.openStarted++;
      if (gen.openMs > 0) await sleep(gen.openMs);
      if (gen.openFail) {
        gen.calls.push({ t: now(), on: "overlay", args: ["openOverlay-fail", spec] });
        throw new Error("fake openOverlay failed");
      }
      const id = H.nextOverlay++;
      H.calls.push({ t: now(), on: "overlay", args: ["openOverlay", spec, id] });
      H.overlays.add(id);
      // 窓の上の帯（spec の最初の子の mod）の写しを、その props で作る。
      const bandProps = spec?.layout?.children?.[0]?.content?.props;
      if (bandProps && H.mod) {
        H.propsNow = bandProps;
        try {
          const band = new H.mod.constructor();
          band.init(bandProps, { timer: { every() {} }, spawn() {}, notify() {} });
          H.bands.set(id, band);
          H.allBands.set(id, band);
        } finally {
          H.propsNow = null;
        }
      }
      const term = spec?.layout?.children?.[1]?.content?.terminal;
      const cp = H.cellPx;
      if (cp && typeof term === "string") {
        // maxW と maxH があれば、窓を herdr app の画面の大きさに切り詰める。
        const width = Math.min(spec.width, cp.maxW ?? Infinity);
        const height = Math.min(spec.height, cp.maxH ?? Infinity);
        const cols = Math.floor((width - cp.padW) / cp.w);
        const rows = Math.floor((height - 26 - cp.padH) / cp.h);
        H.sizes.set(term.replace(/^m1\//, ""), { cols, rows });
      }
      return id;
    },
    panes: () => (H.noPaneIds ? H.panes.map(({ id: _id, ...rest }) => rest) : H.panes),
    layout: () => H.layout(),
    props: () => H.propsNow ?? {},
    run,
    settings: () => H.settings(),
    spaces: () => H.spaces(),
    theme: () => ({}),
    window: () => H.window(),
  };
  // 2 台目の herdr app（#793）。exec、run、openOverlay のほかは 1 台目と同じ偽物で、ペインの配置と focused() も共有する。
  await mkdir(join(tmp, "b", "node_modules", "herdr"), { recursive: true });
  await writeFile(join(tmp, "b", "package.json"), JSON.stringify({ type: "module" }));
  await writeFile(join(tmp, "b", "node_modules", "herdr", "package.json"), pkg("herdr"));
  const herdr = await readFile(join(tmp, "node_modules", "herdr", "index.js"), "utf8");
  await writeFile(join(tmp, "b", "node_modules", "herdr", "index.js"), herdr.replaceAll(g, `${g}B`));
  await copyFile(mainPath, join(tmp, "b", "main.js"));
  globalThis.__herdrFnsB = {
    ...globalThis.__herdrFns,
    exec: (cmd, args, opts) => exec(cmd, args, opts, "b"),
    run: (name, args) => run(name, args, "b"),
    openOverlay: async (spec) => {
      const id = H.nextOverlay++;
      H.calls.push({ t: now(), on: "overlay", args: ["openOverlay", spec, id], side: "b" });
      return id;
    },
    closeOverlay: (id) => {
      H.calls.push({ t: now(), on: "overlay", args: ["closeOverlay", id], side: "b" });
    },
  };
}

let generation = 0;

// settle は、mod m が静かになるまで待つ。静かとは、探索が終わり、探索を起こす印（woken）が残っておらず、hc と sh の呼び出しが無く、
// 知らせを使えるなら知らせの待ちを始めた状態である。limit ms で静かにならなければ、その時の様子を書いた誤りを投げる（確かめの繰り返しが
// 失敗として数え、その確かめを打ち切る。PR #482 のレビューの推奨 1。戻り値を見ずに進むと、落ちた文が原因を指さず、確かめごとに 5 秒延びた）。
// 依頼を書く前に、固定の長さ（300 ms など）を待って静かになったとみなすと、CI の負荷で最初の探索が遅れたときに、探索の呼び出しが
// 依頼の呼び出しの列に混ざる（#479。CI の caseNoScanWhileWoken が、遅れた最初の探索の hc ls を数えて落ちた）。
async function settle(m = H.mod, limit = 5000) {
  const quiet = () => m.lastPoll > 0 && !m.busy && m.woken <= m.lastPoll && H.inflight === 0 && (!H.events || H.watchers.length > 0);
  const deadline = Date.now() + limit;
  while (Date.now() < deadline) {
    if (quiet()) return;
    await sleep(2);
  }
  const state = { lastPoll: m.lastPoll, busy: m.busy, woken: m.woken, inflight: H.inflight, events: H.events, watchers: H.watchers.length };
  throw new Error(`mod が ${limit} ms の間に静かにならない（settle）: ${JSON.stringify(state)}`);
}

// start は、mod の新しい写し（モジュールも新しく読む）を、偽の cx で始め、最初の探索を終えて静かになるまで待つ（settle）。
// file は、一時ディレクトリの中の mod のファイルの名前である。opts.settle が false なら待たない。
async function start(file = "main.js", opts = {}) {
  generation++;
  const url = `${pathToFileURL(join(tmp, file)).href}?g=${generation}`;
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
  H.mod = m;
  if (opts.settle !== false) await settle(m);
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
      H.bodies.set(id, JSON.parse(l[RES + id]));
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
// checks は、見た確かめの数である（流した確かめが 1 つも見なかったら落とす）。
let checks = 0;
function check(name, ok, why) {
  checks++;
  if (ok) {
    console.log(`ok   ${name}`);
  } else {
    console.log(`FAIL ${name}: ${why}`);
    failures.push(name);
  }
}

// 1. 知らせのラベルで依頼を処理する間に、探索の hc ls と hc get を打たない（PR #467 のレビューの必須 1）。
//    依頼の処理（focus の pane.focus）を 200 ms にして、50 ms の刻みの探索が並べば必ず挟まるようにする。
//    最初の探索を終えて静かになってから（start の settle）依頼を書く。静かな間の探索は 2 秒ごと。
//    数えるのは、依頼を書いた後に始めた呼び出しである（書く前に始めた探索の hc ls は、依頼を知りえない）。
async function caseNoScanWhileWoken() {
  reset({ runDelay: { "pane.focus": 200 } });
  await start();
  const t0 = ask("t1", "a1", { op: "focus", terminal: "t3" });
  const t1 = await waitReply("t1", "a1", 3000);
  check("wake: 結果が返る", t1 !== null, "3 秒待っても結果が無い");
  if (t1 === null) return;
  const scans = hcCalls(t0, t1, (a) => a[0] === "ls" || a[0] === "get").filter((c) => c.start >= t0);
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

// 1b. 読み込んだ直後の最初の探索の途中に知らせの依頼が届いても、引き受けから結果までに探索の hc ls と hc get を打たない（#479）。
//     最初の探索を、記録の目印を確かめる sh（探索の始め）に 300 ms かけて遅らせ、その間に依頼を書く（CI の負荷で最初の探索が遅れた場面）。
//     依頼の処理（pane.focus）を 600 ms にして、遅れた探索の続きが処理の間に来るようにする。
//     main.js が最後に終えた探索の時刻を 0 から数えていたときは、最初の探索を切り上げない探索（forced）と扱い、処理の間に hc ls を打った。
async function caseNoScanWhileWokenFirstScan() {
  reset({ runDelay: { "pane.focus": 600 }, checkMs: 300 });
  await start("main.js", { settle: false });
  const deadline = Date.now() + 3000;
  while (Date.now() < deadline && H.watchers.length === 0) await sleep(2);
  check("first: 最初の探索の途中に知らせの待ちを始める", H.watchers.length > 0 && H.mod.busy, `待ち ${H.watchers.length}、探索 ${H.mod.busy}`);
  ask("t1", "a1", { op: "focus", terminal: "t3" });
  const t1 = await waitReply("t1", "a1", 3000);
  check("first: 結果が返る", t1 !== null, "3 秒待っても結果が無い");
  if (t1 === null) return;
  const claim = claimsOf("a1")[0];
  const scans = claim ? hcCalls(claim.start, t1, (a) => a[0] === "ls" || a[0] === "get").filter((c) => c.start >= claim.start) : [];
  check("first: 引き受けから結果までに、最初の探索の hc ls と hc get を打たない", claim && scans.length === 0, `引き受け ${JSON.stringify(claim)}、打った: ${JSON.stringify(scans)}`);
  check("first: 引き受けは 1 回", claimsOf("a1").length === 1, `${claimsOf("a1").length} 回`);
  // 切り上げた最初の探索は、処理の後にやり直す。
  const from = now();
  const until = Date.now() + 3000;
  while (Date.now() < until && hcCalls(from, now(), (a) => a[0] === "ls").length === 0) await sleep(5);
  check("first: 処理の後に探索をやり直す", hcCalls(from, now(), (a) => a[0] === "ls").length > 0, "3 秒待っても探索が無い");
}

// 2. 依頼を処理している間に同じ端末へ書かれた次の依頼を、印を消して見落とさない（PR #467 のレビューの必須 2）。
//    本体の付け直し（1 秒ごと）は真似ないので、見落とせば結果は返らない。
async function caseNextRequestWhileServing() {
  reset({ runDelay: { "pane.focus": 400 } });
  await start();
  ask("t1", "a1", { op: "focus", terminal: "t3" });
  await sleep(200); // a1 の pane.focus の途中
  const tb = ask("t1", "b1", { op: "hello" });
  const ta = await waitReply("t1", "a1", 3000);
  check("next: 前の依頼の結果が返る", ta !== null, "3 秒待っても結果が無い");
  const rb = await waitReply("t1", "b1", 1500);
  check("next: 処理の間に書いた依頼の結果が返る", rb !== null, "1.5 秒待っても結果が無い（印が消えて見落とした）");
  // 前の依頼の残り（約 200 ms と結果の書き込み）と、次の依頼の引き受けと結果の 2 往復。本体の付け直しの 1 秒より短い。
  if (rb !== null) check("next: 処理の間に書いた依頼は前の結果の後すぐ返る", rb - tb < 900, `${rb - tb} ms`);
  // 前の依頼の結果の hc label が返したラベルで、次の依頼を続けて処理する（探索の hc ls と hc get も、印の付け直しも挟まない。
  // PR #467 の再レビューの推奨 3）。処理と並んで動く hc events の待ち（先回りの待ちと、#468 の続けての処理の間の見張り）は、
  // 往復に入らないので数えない。
  const ra = H.replies.get("a1");
  const rb2 = H.replies.get("b1");
  if (ra !== undefined && rb2 !== undefined) {
    const between = hcCalls(ra + 1, rb2, (a) => a[0] !== "events");
    const ok = between.length === 2 && between.every((c) => c.args[0] === "label" && c.args[1] === "t1" && c.args[2] !== `${PENDING}=1`);
    check("next: 前の結果の後は、次の依頼の引き受けと結果の hc label だけ", ok, JSON.stringify(between));
  }
  await sleep(100);
  const left = labelsOf("t1");
  check("next: 終わった後に印とラベルが残らない", Object.keys(left).length === 0, JSON.stringify(left));
}

// 3. 処理の間に書かれた次の依頼をほかの mod が引き受けていたら、印を付け直す（本体の付け直しを待たずに、探索と知らせに見えるように）。
async function caseRemarkForOthers() {
  reset({ runDelay: { "pane.focus": 400 } });
  await start();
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
  const t0 = ask("t1", "a1", { op: "hello" });
  const t1 = await waitReply("t1", "a1", 3500);
  check("scan: 知らせが無くても探索で結果が返る", t1 !== null, "3.5 秒待っても結果が無い");
  if (t1 === null) return;
  check("scan: hc ls で探す", hcCalls(t0, t1, (a) => a[0] === "ls").length > 0, "hc ls を打っていない");
}

// 6. 同じ端末から探す間隔（500 ms）より短い間隔で知らせの依頼が続いても、知らせの処理の間に別の端末へ書かれた（知らせを取りこぼした）
//    依頼を、定期の探索で拾う（PR #467 の再レビューの必須）。t1 に 300 ms ごとに 12 回書き、1 つ目の 60 ms 後に t2 に書く。
async function caseScanNotStarved() {
  reset();
  await start();
  let tb = null;
  const writer = (async () => {
    for (let i = 0; i < 12; i++) {
      ask("t1", `s${i}`, { op: "hello" });
      if (i === 0) {
        await sleep(60);
        tb = ask("t2", "b2", { op: "hello" });
        await sleep(240);
      } else {
        await sleep(300);
      }
    }
  })();
  await sleep(70);
  const rb = await waitReply("t2", "b2", 5000);
  await writer;
  check("starve: 取りこぼした別の端末の依頼の結果が返る", rb !== null, "5 秒待っても結果が無い");
  // main の mod は 568 ms、探索を後ろへずらした版は 4146 ms だった（再レビューの再現。片道 37 ms）。
  if (rb !== null) check("starve: 依頼が続いている間に探索で拾う", rb - tb < 1500, `${rb - tb} ms`);
}

// 6b. 6 と同じく、同じ端末から依頼が処理の長さより短い間隔で続く間に、別の端末へ書かれた依頼を、続いている依頼が尽きる前に処理する（#468）。
//     hc に 80 ms（往復は 120 ms）、このコンピューターの hc に 100 ms かけ、t1 に interval ms ごとに 12 回書き、1 つ目の off ms 後に t2 に書く。
//     off は、t1 の 2 つ目より前（60）、2 つ目の後（interval + 60）、もっと後（interval × 3 + 60）にする（PR #485 のレビューの必須。
//     先回りの待ちが t1 の 2 つ目で戻った後の続けての処理の間に書いた t2 は、見張りの待ちが無いと続けての処理が終わるまで待った）。
//     hc events の最初の行がラベル付きの形（先回りの待ちを使う）と、ラベルの無い形（先回りをやめ、探索で拾う）で流す。
//     長さは負荷で揺れるので、t2 を書いてから t2 の結果までに書かれた t1 の結果の数で比べる（limit 個まで）。
//     直す前の main.js（7c34aff）では、知らせの処理が t1 を 4 回続けて処理し（ラベル付き）、探索が知らせの処理に切り上げられ続け
//     （ラベル無し）、t2 は最後に終えた探索から 2 秒後の切り上げない探索まで待った（150 ms 間隔で 1.7〜2.9 秒）。
async function starveFastCase(firstLine, interval, off, limit) {
  reset({ hcMs: SIZE_HC_MS, localMs: 100, firstLine });
  await start();
  let tb = null;
  const t2w = (async () => {
    await sleep(off);
    tb = ask("t2", "b2", { op: "hello" });
  })();
  const writer = (async () => {
    for (let i = 0; i < 12; i++) {
      ask("t1", `s${i}`, { op: "hello" });
      await sleep(interval);
    }
  })();
  await t2w;
  const rb = await waitReply("t2", "b2", 6000);
  await writer;
  const tag = `starve ${firstLine} ${interval} ms off ${off}`;
  check(`${tag}: 取りこぼした別の端末の依頼の結果が返る`, rb !== null, "6 秒待っても結果が無い");
  if (rb === null) return;
  const at = H.replies.get("b2");
  const between = [...H.replies.entries()].filter(([id, t]) => id.startsWith("s") && t >= tb && t < at).length;
  console.log(`info ${tag}: t2 の結果まで ${rb - tb} ms、その間の t1 の結果 ${between} 個`);
  check(`${tag}: 続いている依頼が尽きる前に、別の端末の依頼を処理する`, between <= limit, `t1 の結果 ${between} 個の後（${rb - tb} ms）`);
}

// 6d. 依頼の印を消す hc label（serveTerminal の終わり）と、本体が次の依頼と印を書くのが重なっても、次の依頼を処理する
//     （PR #485 のレビューの推奨 2）。印を消す hc label が、その間に付いた次の依頼の印まで消すと、本体の付け直し（偽では真似ない）まで
//     探索にも知らせにも見つからない。知らせの無い形（探索だけ）で、引き受けた依頼 w1 を取り下げ（印は残す）、残った印を消す hc label が
//     届いてから処理されるまでの間に b1 を書く。
async function caseClearPendingRace() {
  reset({ hcMs: SIZE_HC_MS, events: false });
  await start();
  const seen = (pred) => H.calls.some((c) => c.on === "m1" && c.args[0] === "label" && c.args[1] === "t1" && pred(c.args.slice(2)));
  const until = async (pred, ms) => {
    const dl = Date.now() + ms;
    while (Date.now() < dl && !seen(pred)) await sleep(1);
    return seen(pred);
  };
  ask("t1", "w1", { op: "hello" });
  const claimed = await until((kvs) => kvs.some((kv) => kv.startsWith(`${CLAIM}w1=`) && kv.length > `${CLAIM}w1=`.length), 4000);
  check("clear: w1 を引き受ける", claimed, "引き受けの hc label が無い");
  // 引き受けの hc label が処理される前に取り下げる（印は残す）。
  setLabels("t1", [`${REQ}w1=`]);
  const clearing = await until((kvs) => kvs.length === 1 && kvs[0] === `${PENDING}=`, 3000);
  check("clear: 残った印を消す hc label を打つ", clearing, JSON.stringify(H.calls.filter((c) => c.args[1] === "t1").map((c) => c.args)));
  ask("t1", "b1", { op: "hello" });
  const rb = await waitReply("t1", "b1", 4000);
  check("clear: 印を消すのと重なって書いた依頼の結果が返る", rb !== null, `4 秒待っても結果が無い（ラベル ${JSON.stringify(labelsOf("t1"))}）`);
}

// 6c. herdr app の命令（run）が戻らなくても、別の端末の依頼は処理する（#468）。run と openOverlay には期限を付ける手段が無いので、
//     知らせの処理の中で戻らない場面で、その間の別の端末の依頼を、切り上げない探索（最後に終えた探索から 2 秒）が拾うことを見る。
async function caseStuckRunOthersServed() {
  reset({ hcMs: SIZE_HC_MS, runDelay: { "pane.focus": 1e9 } });
  await start();
  ask("t1", "f1", { op: "focus", terminal: "t1" });
  const dl = Date.now() + 3000;
  while (Date.now() < dl && !H.calls.some((c) => c.on === "run" && c.args[0] === "pane.focus")) await sleep(5);
  check("stuck: 戻らない pane.focus を呼ぶ", H.calls.some((c) => c.on === "run" && c.args[0] === "pane.focus"), "呼んでいない");
  const tb = ask("t2", "b1", { op: "hello" });
  const rb = await waitReply("t2", "b1", 5000);
  check("stuck: 戻らない命令があっても、別の端末の依頼の結果が返る", rb !== null, `5 秒待っても結果が無い（${tb} ms に書いた）`);
}

// 7. 結果を読んですぐ次を頼み続ける端末があっても、続けて処理するのは SERVE_ROUNDS 回までで、番を空けて別の端末の依頼を処理する。
//    t1 は結果のたびに次の依頼を書く（13 回）。t1 の 1 つ目の処理中に t2 に書く。
async function caseServeRoundsLimit() {
  reset();
  await start();
  H.chain = { term: "t1", prefix: "c", next: 1, last: 12 };
  ask("t1", "c0", { op: "hello" });
  await sleep(30);
  ask("t2", "b2", { op: "hello" });
  const deadline = Date.now() + 6000;
  while (Date.now() < deadline && !(H.replies.has("c12") && H.replies.has("b2"))) await sleep(10);
  const rc = H.replies.get("c12");
  const rb = H.replies.get("b2");
  check("rounds: どちらの端末の依頼も返る", rc !== undefined && rb !== undefined, `c12 ${rc}、b2 ${rb}`);
  if (rc !== undefined && rb !== undefined) {
    check("rounds: 頼み続ける端末の依頼が尽きる前に、別の端末の依頼を処理する", rb < rc, `b2 ${rb} ms、c12 ${rc} ms`);
  }
}

// modCalls は、from から to までの、m1 の hc（hc events の待ちを除く）と窓の命令の呼び出しを、時刻の順に返す。
function modCalls(from, to) {
  return H.calls.filter((c) => c.t >= from && c.t <= to && (c.on === "overlay" || (c.on === "m1" && c.args[0] !== "events")));
}

// callName は、呼び出しを「hc label t1 vi-imitation.claim.p1」のような短い名前にする（失敗の理由に出す）。
function callName(c) {
  if (c.on === "overlay") return c.args[0];
  const kvs = c.args[0] === "label" ? c.args.slice(2).map((kv) => kv.split("=")[0]) : [];
  return ["hc", c.args[0], c.args[1] ?? "", ...kvs].join(" ").trim();
}

// overlayTerminal は、openOverlay の呼び出し c の窓の中の端末の番地を返す。
function overlayTerminal(c) {
  return c.args[1]?.layout?.children?.[1]?.content?.terminal ?? null;
}

// 8. popup_show（#459）は、依頼から窓が出るまでの hc の呼び出しが引き受けの印の 1 回だけで、hc run を打たない。
//    窓を出してから窓の端末にラベル vi-imitation.popup=<依頼の番号> を付け、最後に結果を書く。窓は 1 回だけ開く。
async function casePopupShow() {
  reset();
  await start();
  const t0 = ask("t1", "p1", { op: "popup_show", terminal: "m1/t9", width: 90, height: 80 });
  const t1 = await waitReply("t1", "p1", 3000);
  check("show: 結果が返る", t1 !== null, "3 秒待っても結果が無い");
  if (t1 === null) return;
  const body = H.bodies.get("p1");
  check("show: 結果は誤りの無い窓の端末", body && !body.error && body.terminal === "t9", JSON.stringify(body));
  const calls = modCalls(t0, H.replies.get("p1") ?? t1);
  const names = calls.map(callName);
  const want = ["hc label t1 vi-imitation.claim.p1", "openOverlay", "hc label t9 vi-imitation.popup", "hc label t1 vi-imitation.res.p1"];
  check(
    "show: 引き受け、窓を出す、窓の端末のラベル、結果の順で、ほかの呼び出しを挟まない",
    names.length === want.length && names.every((n, i) => n.startsWith(want[i])),
    JSON.stringify(names),
  );
  const open = calls.find((c) => c.args[0] === "openOverlay");
  check("show: 窓に出すのは依頼の端末", open && overlayTerminal(open) === "m1/t9", JSON.stringify(open?.args[1]));
  // window() が大きさを返しても使わない（#473 の PR #474 のレビューの必須 1）。最初の窓は、1 桁と 1 行の画素を覚える前なので 960 × 600 で開く。
  check("show: 最初の窓の大きさは 960 × 600", open && open.args[1].width === 960 && open.args[1].height === 600, JSON.stringify(open?.args[1]));
  check("show: 窓の端末にラベルを付ける", labelsOf("t9")["vi-imitation.popup"] === "p1", JSON.stringify(labelsOf("t9")));
  // 窓が開いている間の次の popup_show は busy（窓は増やさない）。
  ask("t1", "p2", { op: "popup_show", terminal: "m1/t8" });
  const t2 = await waitReply("t1", "p2", 3000);
  const busy = H.bodies.get("p2");
  check("show: 窓が開いていれば busy", t2 !== null && busy?.busy === true, JSON.stringify(busy));
  const opens = H.calls.filter((c) => c.args[0] === "openOverlay");
  check("show: 窓は 1 回だけ開く", opens.length === 1, `${opens.length} 回`);
  check("show: hc run を打たない", H.calls.filter((c) => c.on === "m1" && c.args[0] === "run").length === 0, "hc run を打った");
}

// 9. popup_show の端末が無い（hc label が誤り）なら、開いた窓を閉じて誤りを返し、端末を hc kill しない。席も空く。
async function casePopupShowGone() {
  reset({ gone: ["t9"] });
  await start();
  const t0 = ask("t1", "p1", { op: "popup_show", terminal: "t9" });
  const t1 = await waitReply("t1", "p1", 3000);
  const body = H.bodies.get("p1");
  check("gone: 誤りを返す", t1 !== null && typeof body?.error === "string" && !body.busy, JSON.stringify(body));
  if (t1 === null) return;
  const names = modCalls(t0, t1).map(callName);
  check("gone: 開いた窓を閉じる", names.includes("openOverlay") && names.includes("closeOverlay") && H.overlays.size === 0, JSON.stringify(names));
  check("gone: 端末を hc kill しない", !names.some((n) => n.startsWith("hc kill")), JSON.stringify(names));
  // 席が空いているので、次の依頼は busy にならない。
  H.gone.clear();
  ask("t1", "p2", { op: "popup_show", terminal: "t9" });
  await waitReply("t1", "p2", 3000);
  const next = H.bodies.get("p2");
  check("gone: 次の popup_show は窓に出る", next && !next.error && next.terminal === "t9", JSON.stringify(next));
}

// 9a. レイアウトに置かれた帯の写しは、待機中にも、依頼を処理した後にも、誤りを返した後にも、文字と背景を描かない（#619）。
//     根の要素に on_size_change だけを付ける（窓の置き場所の材料。#477）。
async function caseBandBlank() {
  const blank = (tag, m) => {
    const names = bandDrawn(m);
    check(`band: ${tag}は文字と背景を描かない`, !names.some((k) => BAND_INK.includes(k)), JSON.stringify(names));
    check(`band: ${tag}も根の要素に on_size_change を付ける`, names.filter((k) => k === "on_size_change").length === 1, JSON.stringify(names));
  };
  reset({ gone: ["t9"] });
  const m = await start();
  blank("待機中", m);
  ask("t1", "p1", { op: "popup_show", terminal: "t9" });
  await waitReply("t1", "p1", 3000);
  const body = H.bodies.get("p1");
  check("band: 誤りの場面を作る（popup_show の端末が無い）", typeof body?.error === "string", JSON.stringify(body));
  blank("誤りを返した後", m);
  H.gone.clear();
  ask("t1", "p2", { op: "popup_show", terminal: "t9" });
  await waitReply("t1", "p2", 3000);
  const next = H.bodies.get("p2");
  check("band: 処理の場面を作る（popup_show で窓に出る）", next && !next.error, JSON.stringify(next));
  blank("依頼を処理した後", m);
  // 窓の上の帯（ドラッグの取っ手と閉じるボタン）は、今までどおり文字を描く。
  const band = [...H.bands.values()][0];
  const names = band ? bandDrawn(band) : [];
  check("band: 窓の上の帯は題と閉じるボタンを描く", names.includes("child"), JSON.stringify(names));
  await endWindow("t9");
}

// 10. popup_show を、探索の経路（hc events が無い）と、前の依頼の結果に続けて処理する経路でも、1 回だけ処理する。
async function casePopupShowPaths() {
  reset({ events: false });
  await start();
  ask("t1", "p1", { op: "popup_show", terminal: "t9" });
  const t1 = await waitReply("t1", "p1", 3500);
  check("paths: 探索で処理する", t1 !== null && !H.bodies.get("p1")?.error, JSON.stringify(H.bodies.get("p1")));
  await sleep(600); // 次の探索も、同じ依頼を処理し直さない
  check("paths: 探索で窓を 1 回だけ開く", H.calls.filter((c) => c.args[0] === "openOverlay").length === 1, JSON.stringify(H.calls.filter((c) => c.on === "overlay")));

  reset({ runDelay: { "pane.focus": 400 } });
  await start();
  ask("t1", "a1", { op: "focus", terminal: "t3" });
  await sleep(200); // a1 の pane.focus の途中に書く
  ask("t1", "p1", { op: "popup_show", terminal: "t9" });
  await waitReply("t1", "a1", 3000);
  const rp = await waitReply("t1", "p1", 1500);
  check("paths: 続けて処理する", rp !== null && !H.bodies.get("p1")?.error, JSON.stringify(H.bodies.get("p1")));
  const ra = H.replies.get("a1");
  const rr = H.replies.get("p1");
  if (ra !== undefined && rr !== undefined) {
    const names = modCalls(ra + 1, rr).map(callName);
    const want = ["hc label t1 vi-imitation.claim.p1", "openOverlay", "hc label t9 vi-imitation.popup", "hc label t1 vi-imitation.res.p1"];
    check(
      "paths: 続けて処理するときも、引き受けの後すぐ窓を出す",
      names.length === want.length && names.every((n, i) => n.startsWith(want[i])),
      JSON.stringify(names),
    );
  }
  await sleep(300);
  check("paths: 続けて処理しても窓を 1 回だけ開く", H.calls.filter((c) => c.args[0] === "openOverlay").length === 1, "2 回以上開いた");
}

// 11. popup_show を知らない mod（#459 より前の mod）は、hello の ops に popup_show を含めず、popup_show の依頼に
//     unknown op popup_show を返す（本体はこの前置きで古い mod と見分け、待たせる client を作らない。mux.ErrHerdrAppModOutdated）。
//     この mod は hello の ops に popup_show を含める。
async function casePopupShowOldMod() {
  reset();
  await start();
  ask("t1", "h1", { op: "hello" });
  await waitReply("t1", "h1", 3000);
  const ops = H.bodies.get("h1")?.ops ?? [];
  check("old: この mod は hello で popup_show を答える", ops.includes("popup_show") && ops.includes("popup"), JSON.stringify(ops));

  reset();
  await start("main_old.js");
  ask("t1", "h1", { op: "hello" });
  await waitReply("t1", "h1", 3000);
  const oldOps = H.bodies.get("h1")?.ops ?? [];
  check("old: 古い mod は hello で popup_show を答えない", oldOps.includes("popup") && !oldOps.includes("popup_show"), JSON.stringify(oldOps));
  ask("t1", "p1", { op: "popup_show", terminal: "t9" });
  await waitReply("t1", "p1", 3000);
  const body = H.bodies.get("p1");
  check("old: 古い mod は unknown op popup_show を返す", body?.error === "unknown op popup_show" && !body.busy, JSON.stringify(body));
  check("old: 古い mod は窓を開かない", H.calls.filter((c) => c.args[0] === "openOverlay").length === 0, "窓を開いた");
}

// claimsOf は、依頼 id の引き受けの印を書く hc label の呼び出しを返す（結果の hc label が印を消すものは除く）。
function claimsOf(id) {
  const k = `${CLAIM}${id}=`;
  return H.calls.filter((c) => c.on === "m1" && c.args[0] === "label" && c.args.slice(2).some((kv) => kv.startsWith(k) && kv.length > k.length));
}

// 12. 探索の hc ls が動いている間に依頼の知らせが届いても、引き受けの hc label は探索の終わりを待たずに始まる（#469）。
//     hc の処理に 80 ms かける。1 往復（行き、処理、戻り）は 120 ms で、引き受けの始まりが知らせ（依頼を書いた時刻）から 1 往復より前であることを見る。
//     探索の hc ls は処理の終わりのラベルで答えるので、探索もこの依頼を見つける。引き受けは 1 回だけである。
async function caseClaimNotBehindScan() {
  const hcMs = 80;
  reset({ hcMs });
  await start(); // 最初の探索を終え、待ちを始める。次の探索は 2 秒ごと
  const from = now();
  const deadline = Date.now() + 4000;
  let ls = null;
  while (Date.now() < deadline) {
    ls = H.calls.find((c) => c.on === "m1" && c.args[0] === "ls" && c.args[3] === `${PENDING}=1` && c.t >= from);
    if (ls) break;
    await sleep(1);
  }
  check("claim: 探索の hc ls が始まる", ls, "4 秒待っても探索が無い");
  if (!ls) return;
  const t0 = ask("t1", "a1", { op: "hello" });
  const t1 = await waitReply("t1", "a1", 3000);
  check("claim: 結果が返る", t1 !== null && !H.bodies.get("a1")?.error, JSON.stringify(H.bodies.get("a1")));
  await sleep(400); // 探索の残りと、処理の後の探索を終える
  const claims = claimsOf("a1");
  check("claim: 探索と知らせが同じ依頼を二重に引き受けない（引き受けの hc label は 1 回）", claims.length === 1, `${claims.length} 回`);
  // 探索の hc ls は依頼の端末を返すが、知らせが処理している途中の端末なので、探索は hc get を打たない（servingTerms。PR #470 のレビューの推奨 2）。
  const gets = hcCalls(t0, t1, (a) => a[0] === "get");
  check("claim: 知らせが処理している端末に、探索が hc get を打たない", gets.length === 0, JSON.stringify(gets));
  if (claims.length === 0) return;
  const rtt = 2 * ONE_WAY_MS + hcMs;
  const d = claims[0].start - t0;
  console.log(`info claim: 知らせから引き受けの hc label の始まりまで ${d} ms（1 往復は ${rtt} ms）`);
  check("claim: 引き受けの始まりは知らせから 1 往復より前", d < rtt, `${d} ms`);
}

// 17. 切り上げない探索（最後に終えた探索から 2 秒を超えた。forced）の hc ls が、知らせの処理している途中の端末を返しても、
//     探索はその端末に hc get を打たない（servingTerms。PR #470 のレビューの推奨 2）。切り上げる探索では cut が先に止めるので、
//     飛ばしが効くのはこの場面である。最後に終えた探索を古くして、次の探索を切り上げないものにする。
async function caseForcedScanSkipsServing() {
  const hcMs = 80;
  reset({ hcMs });
  const m = await start();
  m.lastFull = 0;
  const from = now();
  const deadline = Date.now() + 4000;
  let ls = null;
  while (Date.now() < deadline) {
    ls = H.calls.find((c) => c.on === "m1" && c.args[0] === "ls" && c.args[3] === `${PENDING}=1` && c.t >= from);
    if (ls) break;
    await sleep(1);
  }
  check("forced: 探索の hc ls が始まる", ls, "4 秒待っても探索が無い");
  if (!ls) return;
  const t0 = ask("t1", "f1", { op: "hello" });
  const t1 = await waitReply("t1", "f1", 3000);
  check("forced: 結果が返る", t1 !== null, "3 秒待っても結果が無い");
  if (t1 === null) return;
  const gets = hcCalls(t0, t1, (a) => a[0] === "get");
  check("forced: 知らせが処理している端末に、切り上げない探索も hc get を打たない", gets.length === 0, JSON.stringify(gets));
  await sleep(300);
  check("forced: 引き受けの hc label は 1 回", claimsOf("f1").length === 1, `${claimsOf("f1").length} 回`);
}

// 13. hc events で待てる間は、依頼の後も探索の間隔を 2 秒のままにする（処理の後の 1 回の探索を除く）。待てなければ 500 ms ごとに探す（#469）。
async function caseIdleWhileEvents() {
  const pendingLs = (from, to) => hcCalls(from, to, (a) => a[0] === "ls" && a[3] === `${PENDING}=1`);
  reset();
  await start();
  ask("t1", "a1", { op: "hello" });
  const t1 = await waitReply("t1", "a1", 3000);
  check("idle: 結果が返る", t1 !== null, "3 秒待っても結果が無い");
  await sleep(300); // 処理の後の探索を終える
  const from = now();
  await sleep(1500);
  const ls = pendingLs(from, now());
  check("idle: 知らせで待てる間は、依頼の後も探索の間隔を縮めない", ls.length <= 1, `1.5 秒に ${ls.length} 回`);

  reset({ events: false });
  await start();
  ask("t1", "a1", { op: "hello" });
  const t2 = await waitReply("t1", "a1", 3500);
  check("idle: 待てなくても探索で結果が返る", t2 !== null, "3.5 秒待っても結果が無い");
  const from2 = now();
  await sleep(1500);
  const ls2 = pendingLs(from2, now());
  check("idle: 知らせで待てなければ、依頼の後は短い間隔で探す", ls2.length >= 2, `1.5 秒に ${ls2.length} 回`);
}

// 14. 記録の書き出しを、知らせの処理の後に待たない。待つと、書き出しの間に書かれた次の依頼に知らせで気づけない（#469）。
//     書き出しに 100 ms かける。前の結果を読んだ 60 ms 後に次の依頼を書き、引き受けの始まりが 1 往復より前であることを見る。
async function caseTraceFlushNotWaited() {
  const hcMs = 80;
  reset({ traceOn: true, traceMs: 100, hcMs });
  await start();
  ask("t1", "a1", { op: "hello" });
  const r1 = await waitReply("t1", "a1", 3000);
  check("flush: 前の依頼の結果が返る", r1 !== null, "3 秒待っても結果が無い");
  if (r1 === null) return;
  await sleep(60);
  const t0 = ask("t1", "a2", { op: "hello" });
  const r2 = await waitReply("t1", "a2", 3000);
  check("flush: 次の依頼の結果が返る", r2 !== null, "3 秒待っても結果が無い");
  const claims = claimsOf("a2");
  if (claims.length === 0) return;
  const rtt = 2 * ONE_WAY_MS + hcMs;
  const d = claims[0].start - t0;
  console.log(`info flush: 次の依頼を書いてから引き受けの hc label の始まりまで ${d} ms（1 往復は ${rtt} ms）`);
  check("flush: 書き出しを待たずに、次の依頼に知らせで気づく", d < rtt, `${d} ms`);
  await sleep(300);
  check("flush: 記録は書き出される", H.traceLines.some((s) => JSON.parse(s).kind === "req"), `${H.traceLines.length} 行`);
  const lines = H.traceLines.map((s) => JSON.parse(s));
  const hc = lines.find((l) => l.kind === "hc" && l.name === "label");
  check("flush: hc の行に呼び出しの始めの時刻と長さがある", hc && typeof hc.start === "string" && hc.ms >= hcMs, JSON.stringify(hc));
  const served = lines.find((l) => l.kind === "wake" && l.name === "served");
  check(
    "flush: 知らせの処理の行に待った長さと処理の長さがある",
    served && typeof served.result?.waited_ms === "number" && typeof served.result?.ms === "number",
    JSON.stringify(served),
  );
  const scan = lines.find((l) => l.kind === "scan");
  check("flush: 探索の行に長さとマシンごとの hc ls の長さがある", scan && typeof scan.result?.ms === "number" && typeof scan.result?.ls_ms?.m1 === "number", JSON.stringify(scan));
}

// 14b. hc の 1 回が HC_SLOW_MS（1 秒）以上かかったら、記録の行に slow の印、そのとき返っていなかったほかの hc の数（hc_running）と、
//      machines() のそのマシンの項目（machine）を足す。速い行には足さない（#585）。端末 t1 の hc label に 1,100 ms かける。
async function caseTraceSlowHc() {
  reset({ traceOn: true, labelMs: { t1: 1100 } });
  await start();
  ask("t1", "s1", { op: "hello" });
  const r = await waitReply("t1", "s1", 5000);
  check("slow: 依頼の結果が返る", r !== null, "5 秒待っても結果が無い");
  if (r === null) return;
  await sleep(300);
  const lines = H.traceLines.map((s) => JSON.parse(s)).filter((l) => l.kind === "hc");
  const slow = lines.find((l) => l.name === "label" && l.ms >= 1000);
  check(
    "slow: 遅い hc の行に印とほかの hc の数とマシンの項目がある",
    slow && slow.slow === true && typeof slow.hc_running === "number" && slow.machine?.name === "m1",
    JSON.stringify(slow),
  );
  const fast = lines.filter((l) => l.ms < 1000);
  check(
    "slow: 速い hc の行には足さない",
    fast.length > 0 && fast.every((l) => !("slow" in l) && !("hc_running" in l) && !("machine" in l)),
    `${fast.length} 行`,
  );
}

// 15. popup_show の窓を出してから窓の端末にラベルを付け終えるまでに、並んで動く探索が窓を閉じない（#469 で番を外した後の守り）。
//     窓の端末のラベルに 700 ms かけ、最後に終えた探索を古くして、知らせの処理の間にも探索を走らせる。
async function casePopupShowScanRace() {
  reset({ labelMs: { t9: 700 } });
  const m = await start();
  m.lastFull = 0;
  const t0 = ask("t1", "p1", { op: "popup_show", terminal: "t9" });
  const t1 = await waitReply("t1", "p1", 3000);
  const body = H.bodies.get("p1");
  check("race: 結果は誤りの無い窓の端末", t1 !== null && body && !body.error && body.terminal === "t9", JSON.stringify(body));
  if (t1 === null) return;
  const open = H.calls.find((c) => c.args[0] === "openOverlay");
  const label = H.calls.find((c) => c.on === "m1" && c.args[0] === "label" && c.args[1] === "t9");
  const raced = open && label ? hcCalls(open.t, label.t + 700, (a) => a[0] === "ls") : [];
  check("race: 窓を開く途中に探索が並んで動く", raced.length > 0, JSON.stringify(modCalls(t0, t1).map(callName)));
  check("race: 窓を閉じない", H.overlays.size === 1 && !H.calls.some((c) => c.args[0] === "closeOverlay"), JSON.stringify(modCalls(t0, now()).map(callName)));
}

// 16. 探索が依頼の端末を hc get で読み、引き受けの hc label を送っている間に、遅れた知らせが同じ依頼のラベルで届いても、
//     知らせの処理はその依頼を引き受けない（処理中の依頼の集合 inFlight。PR #470 のレビューの推奨 2）。
//     hc の処理に 80 ms かけ、探索の hc ls が始まった直後に依頼を書く。探索は hc ls（残り約 100 ms）、hc get（120 ms）、
//     引き受け（120 ms）と進むので、依頼から約 220〜340 ms の間は探索が引き受けの途中にいる。知らせの遅れを 220、260、300 ms にずらして流す。
async function caseLateWakeWhileScanClaims() {
  const hcMs = 80;
  reset({ hcMs, eventDelay: 0 });
  await start();
  for (const [i, delay] of [220, 260, 300].entries()) {
    H.eventDelay = delay;
    const from = now();
    const deadline = Date.now() + 4000;
    let ls = null;
    while (Date.now() < deadline) {
      ls = H.calls.find((c) => c.on === "m1" && c.args[0] === "ls" && c.args[3] === `${PENDING}=1` && c.t >= from);
      if (ls) break;
      await sleep(1);
    }
    check(`late ${delay}: 探索の hc ls が始まる`, ls, "4 秒待っても探索が無い");
    if (!ls) return;
    const id = `l${i}`;
    ask("t1", id, { op: "hello" });
    const r = await waitReply("t1", id, 3000);
    check(`late ${delay}: 結果が返る`, r !== null, "3 秒待っても結果が無い");
    await sleep(delay + 300); // 遅れた知らせの処理を終える
    const claims = claimsOf(id);
    const results = H.calls.filter((c) => c.on === "m1" && c.args[0] === "label" && c.args.slice(2).some((kv) => kv.startsWith(`${RES}${id}=`)));
    check(
      `late ${delay}: 引き受けと結果の hc label は 1 回ずつ`,
      claims.length === 1 && results.length === 1,
      `引き受け ${claims.length} 回、結果 ${results.length} 回`,
    );
  }
  H.eventDelay = 0;
}

// endWindow は、窓の端末 term の中のコマンドが終わったものとして（印のラベルを消す）、mod が窓を閉じるまで待つ。
async function endWindow(term) {
  setLabels(term, ["vi-imitation.popup="]);
  const deadline = Date.now() + 3000;
  while (Date.now() < deadline && H.overlays.size > 0) await sleep(10);
  // 窓を閉じた探索の残り（hc ls）と記録の書き出しを終えてから、次の依頼を書く（次の依頼の呼び出しの列に混ぜない）。
  await settle();
  return H.overlays.size === 0;
}

// showOnce は、t1 から窓の端末 term を popup_show で出し（幅 90%、高さ 80%）、openOverlay の引数と、依頼から結果までの呼び出しの名前を返す。
async function showOnce(id, term) {
  const t0 = ask("t1", id, { op: "popup_show", terminal: `m1/${term}`, width: 90, height: 80 });
  const t1 = await waitReply("t1", id, 3000);
  if (t1 === null) return null;
  const calls = modCalls(t0, H.replies.get(id) ?? t1);
  const open = calls.find((c) => c.args[0] === "openOverlay");
  return { spec: open?.args[1], names: calls.map(callName), body: H.bodies.get(id) };
}

const SHOW_ORDER = ["hc label t1 vi-imitation.claim.", "openOverlay", "hc label ", "hc label t1 vi-imitation.res."];
const inOrder = (names) => names.length === SHOW_ORDER.length && names.every((n, i) => n.startsWith(SHOW_ORDER[i]));

// 18. 窓の大きさの材料（#473）。window() が大きさを返す、返さない（空のもの）、null を返す、投げる、のどれでも、最初の窓は 960 × 600 で開き、
//     依頼から結果までの呼び出しは 4 つのまま（材料のために hc を打たない）。結果の diag に、窓の画素、依頼の百分率、window() の値の形か誤り、
//     元の端末の桁と行（引き受けの hc label）、桁と行の分かるペインの端末、窓を出した直後の窓の端末の桁と行（窓の端末の hc label）が入る。
//     mod の記録にも、kind が diag の行で同じものを書く。2 つ目の窓では、前に依頼を書いた別のペイン（t2）の桁と行も入る。
async function caseDiag() {
  for (const [what, window] of [
    ["大きさ", () => ({ size: { width: 1200, height: 900 }, visible: true })],
    ["空", () => ({ buttons: false, visible: true })],
    ["null", () => null],
    [
      "投げる",
      () => {
        throw new Error("no window");
      },
    ],
  ]) {
    reset({ traceOn: true, window, sizes: { t1: { cols: 238, rows: 68 }, t2: { cols: 116, rows: 68 }, t9: { cols: 116, rows: 30 } } });
    await start();
    const first = await showOnce("p1", "t9");
    check(`diag ${what}: 最初の窓は 960 × 600`, first && first.spec?.width === 960 && first.spec?.height === 600, JSON.stringify(first?.spec));
    check(`diag ${what}: 材料のために hc を足さない`, first && inOrder(first.names), JSON.stringify(first?.names));
    const d = first?.body?.diag;
    const winOk = what === "投げる" ? d?.win?.error === "no window" : JSON.stringify(d?.win) === JSON.stringify(window());
    check(`diag ${what}: window() の値の形か誤り`, winOk, JSON.stringify(d?.win));
    check(
      `diag ${what}: 画素、百分率、元の端末と窓の端末の桁と行`,
      d?.px?.w === 960 && d?.px?.h === 600 && d?.pct?.w === 90 && d?.pct?.h === 80 && d?.src?.c === 238 && d?.src?.r === 68 && d?.win0?.c === 116 && d?.win0?.r === 30,
      JSON.stringify(d),
    );
    check(`diag ${what}: panes() の項目の数と形`, d?.panes?.n === 3 && d?.panes?.first?.terminal === "m1/t1", JSON.stringify(d?.panes));
    await sleep(200);
    const lines = H.traceLines.map((s) => JSON.parse(s)).filter((l) => l.kind === "diag");
    check(`diag ${what}: mod の記録に diag の行がある`, lines.length === 1 && lines[0].result?.win0?.c === 116, JSON.stringify(lines));
    if (what !== "大きさ") continue;
    // 別のペイン t2 から依頼を書いた後の窓には、t2 の桁と行も入る。
    check(`diag ${what}: 窓を閉じる`, await endWindow("t9"), "3 秒待っても閉じない");
    ask("t2", "h2", { op: "hello" });
    await waitReply("t2", "h2", 3000);
    await sleep(300);
    const second = await showOnce("p2", "t9");
    const tab = second?.body?.diag?.tab ?? [];
    check(
      `diag ${what}: 桁と行の分かるペインの端末`,
      tab.some((x) => x.t === "m1/t1" && x.c === 238) && tab.some((x) => x.t === "m1/t2" && x.c === 116 && x.r === 68),
      JSON.stringify(tab),
    );
  }
}


// 19. 材料を集める処理がどこで投げても、窓は開き、結果も返る（PR #474 の再レビューの必須 1）。
//     panes() の最初の項目を、terminal の getter が投げるものと、キーの列挙（ownKeys）が投げる Proxy にする。材料は { error } になる。
async function caseDiagThrows() {
  const getter = {
    id: "p1",
    get terminal() {
      throw new Error("getter");
    },
  };
  const proxy = new Proxy(
    { id: "p1", terminal: "m1/t1" },
    {
      ownKeys() {
        throw new Error("ownKeys");
      },
    },
  );
  for (const [what, item] of [
    ["getter", getter],
    ["Proxy", proxy],
  ]) {
    reset({ sizes: { t1: { cols: 238, rows: 68 }, t9: { cols: 116, rows: 30 } } });
    await start();
    const normal = H.panes;
    H.panes = [item, ...normal.slice(1)];
    const r = await showOnce("p1", "t9");
    H.panes = normal;
    check(`throws ${what}: 窓を開く`, r && r.spec?.width === 960 && r.spec?.height === 600, JSON.stringify(r?.names));
    check(`throws ${what}: 結果は誤りの無い窓の端末`, r && !r.body?.error && r.body?.terminal === "t9", JSON.stringify(r?.body));
    check(`throws ${what}: 材料は誤りの文言`, r && r.body?.diag?.error === what.replace("Proxy", "ownKeys"), JSON.stringify(r?.body?.diag));
  }
}

// 20. 材料で結果のラベルが長くなって hc label が失敗したら、材料を外して 1 回だけ書き直し、結果を返す（PR #474 の再レビューの推奨 1）。
async function caseDiagLabelTooLong() {
  reset({ labelMax: 200, sizes: { t1: { cols: 238, rows: 68 }, t9: { cols: 116, rows: 30 } } });
  await start();
  const t0 = ask("t1", "p1", { op: "popup_show", terminal: "m1/t9", width: 90, height: 80 });
  const t1 = await waitReply("t1", "p1", 3000);
  const body = H.bodies.get("p1");
  check("long: 結果が返る", t1 !== null && !body?.error && body?.terminal === "t9", JSON.stringify(body));
  check("long: 材料は書けなかった印", typeof body?.diag?.error === "string" && body.diag.error.startsWith("result label failed"), JSON.stringify(body?.diag));
  if (t1 === null) return;
  const results = hcCalls(t0, t1, (a) => a[0] === "label" && a.some((x) => x.startsWith(`${RES}p1=`)));
  check("long: 結果の hc label は 2 回（失敗と書き直し）", results.length === 2, `${results.length} 回`);
}

// CELL は、窓の大きさの確かめ（#473）の偽の herdr app の本当の 1 桁と 1 行（論理ピクセル）と窓の中の余白である。
// 窓 960 × 600 の端末が、2026-11-30 のオーナーの記録と同じ 116 × 30 になる（(960 − 32) / 8、(600 − 26 − 4) / 19）。
// mod の見積もりの 1 桁（960 / 116 ≒ 8.28）は、余白の分だけ本当の 1 桁（8）より約 3% 大きい。
const CELL = { w: 8, h: 19, padW: 32, padH: 4 };
// hcMs は、偽の hc の 1 回の処理の長さである（1 往復は 2 × ONE_WAY_MS + hcMs = 120 ms。実物の 92〜165 ms に近い）。
const SIZE_HC_MS = 80;

// showFrom は、端末 from から窓の端末 term を popup_show で出し（幅 90%、高さ 80%）、窓を出した時刻（依頼から）と、openOverlay の引数と、
// 依頼から結果までの呼び出しの名前と、結果を返す。窓が閉じるまで待つ（次に開けるように）。
async function showFrom(from, id, term, pct = { w: 90, h: 80 }) {
  const t0 = ask(from, id, { op: "popup_show", terminal: `m1/${term}`, width: pct.w, height: pct.h });
  const t1 = await waitReply(from, id, 3000);
  if (t1 === null) return null;
  const calls = modCalls(t0, H.replies.get(id) ?? t1);
  const open = calls.find((c) => c.args[0] === "openOverlay");
  const names = calls.map((c) => callName(c).replace(`hc label ${from} `, "hc label t1 "));
  const closed = await endWindow(term);
  return { spec: open?.args[1], openMs: open ? open.t - t0 : null, names, body: H.bodies.get(id), closed };
}

// sizeScene は、偽の herdr のペインの並び panes（tab を持つ）と端末の桁と行 sizes で、before の端末から hello を頼んで桁と行を覚えさせた後、
// t1 から窓を times 回開き、開いた結果の一覧を返す。
async function sizeScene(panes, sizes, before, times) {
  reset({ cellPx: CELL, sizes, hcMs: SIZE_HC_MS });
  H.panes = panes;
  H.focused = { pane: panes[0].pane, terminal: panes[0].terminal, tab: panes[0].tab };
  await start();
  for (const [i, term] of before.entries()) {
    ask(term, `h${i}`, { op: "hello" });
    await waitReply(term, `h${i}`, 3000);
  }
  // 処理の後の 1 回の探索（hc ls と hc get）を終えてから開く（窓を出すまでの呼び出しの列に混ぜない）。
  await settle();
  const out = [];
  for (let i = 0; i < times; i++) out.push(await showFrom("t1", `s${i}`, "t9"));
  return out;
}

// 21. 窓の大きさを、見積もった画面の大きさに対する百分率にする（#473）。mod を読み込んだ直後から、全画面（238 × 68）、左右に割った
//     （116 × 68 が 2 つ）、上下に割った（238 × 33 と 238 × 34）のどれか 1 つの場面だけで、t1 から 4 回開く（覚えた画面の値が無い間）。
//     - 最初の 1 回は、1 桁と 1 行を覚える前なので 960 × 600（why が no-cell）。その窓の端末の桁と行（116 × 30）から 1 桁と 1 行を覚える
//     - 2 回目からは見積もりで開き、画素は期待どおりで、繰り返しても変わらない
//     - 窓は、見積もった画面（diag.size.scr の w と h）と、偽の herdr app の本当のタブの領域（桁 × 8、行 × 19）を超えない
//     - 依頼から結果までの呼び出しは 4 つのままで、窓を出すまでの長さは、見積もりで開いても 960 × 600 で開いたときより伸びない
//     全画面では、ほかのタブ（tab2）の古い大きな端末（300 × 90）より、ペインが 1 つのタブの元の端末を画面とする。
//     左右に半分ずつ割った場面は、全画面を見ていないので並びを決められず、小さい側に倒す（全画面を見た後は caseSizeRemembered）。
//     上下に割った場面は、2 つのペインの行が違うので上下と決まる。
async function caseSizeEstimate() {
  const other = { pane: "p3", terminal: "m1/t3", tab: "tab2" };
  const scenes = [
    {
      name: "全画面",
      panes: [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }, other],
      sizes: { t1: { cols: 238, rows: 68 }, t3: { cols: 300, rows: 90 } },
      area: { c: 238, r: 68 },
      want: { width: 1772, height: 1040 },
    },
    {
      name: "左右（全画面を見る前）",
      panes: [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }, { pane: "p2", terminal: "m1/t2", tab: "tab1" }],
      sizes: { t1: { cols: 116, rows: 68 }, t2: { cols: 116, rows: 68 } },
      area: { c: 233, r: 68 },
      // 並びを決められないので 116 × 68 と見て、幅は 960 × 90% が下限の 960 に当たる。
      want: { width: 960, height: 1040 },
    },
    {
      name: "上下（全画面を見る前）",
      panes: [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }, { pane: "p2", terminal: "m1/t2", tab: "tab1" }],
      sizes: { t1: { cols: 238, rows: 33 }, t2: { cols: 238, rows: 34 } },
      area: { c: 238, r: 68 },
      // 2 つのペインの桁が同じで行が違うので上下に割ったと決まり（左右なら行が同じになる）、画面は 238 × 67（行は和）。
      // 1 回目の見積もり（2 回目の窓）から決まる。
      want: { width: 1772, height: 1025 },
    },
  ];
  for (const s of scenes) {
    const rs = await sizeScene(s.panes, s.sizes, ["t2", "t3"].filter((t) => s.sizes[t]), 4);
    const n = s.name;
    if (rs.some((r) => r === null || !r.spec || !r.closed)) {
      check(`size ${n}: 4 回開いて閉じる`, false, JSON.stringify(rs.map((r) => r && { spec: r.spec, closed: r.closed })));
      continue;
    }
    const [first, ...rest] = rs;
    check(
      `size ${n}: 最初は 960 × 600（1 桁と 1 行を覚える前）`,
      first.spec.width === 960 && first.spec.height === 600 && first.body.diag?.size?.why === "no-cell" && first.body.diag?.learn === "learned",
      JSON.stringify(first.body.diag),
    );
    const px = rest.map((r) => `${r.spec.width}x${r.spec.height}`);
    check(`size ${n}: 2 回目からは期待どおりの画素で、繰り返しても変わらない`, px.every((p) => p === `${s.want.width}x${s.want.height}`), JSON.stringify(px));
    check(
      `size ${n}: 見積もりで決め、覚えた 1 桁と 1 行を変えない`,
      rest.every((r) => r.body.diag?.size?.why === "estimate" && r.body.diag?.learn === "kept"),
      JSON.stringify(rest.map((r) => [r.body.diag?.size, r.body.diag?.learn])),
    );
    const scr = rest[0].body.diag?.size?.scr;
    check(
      `size ${n}: 見積もった画面を超えない`,
      rest.every((r) => scr && r.spec.width <= scr.w && r.spec.height <= scr.h),
      JSON.stringify(scr),
    );
    check(
      `size ${n}: 本当のタブの領域を超えない`,
      rest.every((r) => r.spec.width <= s.area.c * CELL.w && r.spec.height <= s.area.r * CELL.h),
      `${px[0]}、領域 ${s.area.c * CELL.w}x${s.area.r * CELL.h}`,
    );
    check(`size ${n}: 呼び出しは 4 つのまま`, rs.every((r) => inOrder(r.names)), JSON.stringify(rs.map((r) => r.names)));
    // 窓を出すまでは、知らせの待ち（片道）と引き受けの 1 往復（120 ms）。見積もりは hc を打たないので、960 × 600 のときと同じ長さに収まる。
    const ms = rs.map((r) => r.openMs);
    const limit = 3 * ONE_WAY_MS + 2 * ONE_WAY_MS + SIZE_HC_MS;
    // 見積もりで開く 2〜4 回目は、短い方から 2 つ目（中央）で比べる。見積もりのために hc を打てば、どの回も 1 往復伸びる。1 回ずつ比べると、
    // 負荷で 1 回だけ遅れた回で落ちる（2026-12-01 に、手元の CPU の負荷の下で 10 回に 1 回、[141,140,140,164] ms。#476）。
    const mid = [...ms.slice(1)].sort((a, b) => a - b)[1];
    check(`size ${n}: 窓を出すまでの長さが伸びない`, ms[0] < limit && mid < limit && mid - ms[0] < ONE_WAY_MS, `${JSON.stringify(ms)} ms（上限 ${limit} ms）`);
    console.log(`info size ${n}: ${px[0]}、依頼から窓まで ${JSON.stringify(ms)} ms`);
  }
}

// 22. 窓に合わせる前の桁と行（待たせた端末の 200 × 120）のような、ありえない値からは 1 桁と 1 行を覚えず、960 × 600 のままにする。
async function caseSizeImplausible() {
  reset({ sizes: { t1: { cols: 238, rows: 68 }, t9: { cols: 200, rows: 120 } } });
  H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
  await start();
  const rs = [];
  for (let i = 0; i < 2; i++) rs.push(await showFrom("t1", `i${i}`, "t9"));
  check(
    "implausible: 960 × 600 のまま",
    rs.every((r) => r?.spec?.width === 960 && r.spec.height === 600 && r.body.diag?.size?.why === "no-cell" && r.body.diag?.learn === "implausible"),
    JSON.stringify(rs.map((r) => r && [r.spec?.width, r.spec?.height, r.body.diag?.size, r.body.diag?.learn])),
  );
}

// 23. 画面が小さくなった（元の端末の桁と行が前に見た値から変わった）後は、その前に見たほかの端末の大きな値を見積もりに使わない
//     （PR #474 のレビューの必須 2）。t1 と t2 は同じタブを左右に割ったもの（116 × 68 が 2 つ）で、覚えた画面は t3（ペインが 1 つのタブ）の
//     238 × 68。t1 が 147 × 42 になってから開くと、2 つに割ったタブの t1 が幅も高さも小さいので、覚えた値と t2 の古い値を捨てる。
async function caseSizeScreenShrunk() {
  reset({ cellPx: CELL, sizes: { t1: { cols: 116, rows: 68 }, t2: { cols: 116, rows: 68 }, t3: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS });
  H.panes = [
    { pane: "p1", terminal: "m1/t1", tab: "tab1" },
    { pane: "p2", terminal: "m1/t2", tab: "tab1" },
    { pane: "p3", terminal: "m1/t3", tab: "tab2" },
  ];
  await start();
  const learn = await showFrom("t3", "a0", "t9"); // 1 桁と 1 行を覚える
  check("shrunk: 1 桁と 1 行を覚える", learn?.body?.diag?.learn === "learned", JSON.stringify(learn?.body?.diag));
  ask("t1", "h1", { op: "hello" });
  await waitReply("t1", "h1", 3000);
  ask("t2", "h2", { op: "hello" });
  await waitReply("t2", "h2", 3000);
  const before = await showFrom("t1", "a1", "t9");
  check("shrunk: 変わる前は覚えた画面（t3 の 238 × 68）で開く", before?.body?.diag?.size?.scr?.c === 238 && before.body.diag.size.scr.r === 68, JSON.stringify(before?.body?.diag?.size));
  // 2 つに割ったタブの t1 が、幅も高さも覚えた画面より小さくなった。画面が小さくなったと見て、覚えた値と、t2 と t3 の古い値を使わない。
  H.sizes.set("t1", { cols: 147, rows: 42 });
  const after = await showFrom("t1", "a2", "t9");
  const size = after?.body?.diag?.size;
  check(
    "shrunk: 変わった後は覚えた値と t2 の古い値を数えない",
    size?.scr?.c === 147 && size.scr.r === 42 && size.scr.n === 1 && size.scr.drop === "shrunk",
    JSON.stringify(size),
  );
  // 147 × 960 / 116 × 90% と 42 × 574 / 30 × 80% を切り捨てる。本当の画面（147 × 8、42 × 19）を超えない。
  check(
    "shrunk: 小さくなった画面に収まる",
    after?.spec?.width === 1094 && after.spec.height === 642 && after.spec.width <= 147 * CELL.w && after.spec.height <= 42 * CELL.h,
    JSON.stringify(after?.spec && [after.spec.width, after.spec.height]),
  );
}

// NOMAX は、herdr app の窓を最大化していない window() である（2026-11-30 のオーナーの記録の 4 回とも、maximized と fullscreen は false）。
const NOMAX = () => ({ maximized: false, fullscreen: false });

// 24. 文字の大きさを変えたとき（PR #475 のレビューの必須 2 の入力の列）。ペインが 1 つのタブで、herdr app は窓をタブの領域
//     （桁 × 1 桁、行 × 1 行）に切り詰める。
//     - 文字を小さくする（1 桁 6、1 行 14。t1 は 317 × 92）: 1 回目は古い 1 桁と 1 行で開いてはみ出し（切り詰められ）、測った小さい値へ直す
//       （shrunk）。2 回目は 960 × 600 で測り直し（probe）、3 回目から画面に収まり、繰り返しても変わらない
//     - 文字を戻す（8 × 19。t1 は 238 × 68）: 1 回目は小さい 1 桁と 1 行で小さめに開き、測った値が大きいので測り直しを決める（truncated）。
//       2 回目は 960 × 600 で測り直して大きい側へ置き換え（relearned）、3 回目から 1772 × 1040 に戻る
//     - 同じタブを左右に割る（相手は vi-imitation でない）: 覚えた画面で 1772 × 1040 のまま
async function caseSizeCellChanges() {
  reset({ cellPx: { ...CELL, maxW: 238 * 8, maxH: 68 * 19 }, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, window: NOMAX });
  const t1 = { pane: "p1", terminal: "m1/t1", tab: "tab1" };
  H.panes = [t1];
  await start();
  const rows = [];
  const open = async (label, id) => {
    const r = await showFrom("t1", id, "t9");
    rows.push(`${label} ${px(r)} ${r?.body?.diag?.size?.why} ${r?.body?.diag?.learn}`);
    return r;
  };
  await open("初回", "c0");
  const base = await open("全画面", "c1");
  check("cell: 全画面は 1772 × 1040", px(base) === "1772x1040", rows.join(" / "));

  H.cellPx = { w: 6, h: 14, padW: CELL.padW, padH: CELL.padH, maxW: 317 * 6, maxH: 92 * 14 };
  H.sizes.set("t1", { cols: 317, rows: 92 });
  const s1 = await open("小1", "c2");
  const s2 = await open("小2", "c3");
  const s3 = await open("小3", "c4");
  const s4 = await open("小4", "c5");
  check("cell: 文字を小さくした 1 回目は古い値で開き、小さい側へ直す", s1?.body?.diag?.learn === "shrunk", rows.join(" / "));
  check("cell: 2 回目は 960 × 600 で測り直す", px(s2) === "960x600" && s2.body.diag?.size?.why === "probe", rows.join(" / "));
  check(
    "cell: 3 回目から画面（317 × 6、92 × 14）に収まり、繰り返しても変わらない",
    s3?.spec && s3.spec.width <= 317 * 6 && s3.spec.height <= 92 * 14 && px(s3) === px(s4) && s4.body.diag?.learn === "kept",
    rows.join(" / "),
  );

  H.cellPx = { ...CELL, maxW: 238 * 8, maxH: 68 * 19 };
  H.sizes.set("t1", { cols: 238, rows: 68 });
  const g1 = await open("戻1", "c6");
  const g2 = await open("戻2", "c7");
  const g3 = await open("戻3", "c8");
  const g4 = await open("戻4", "c9");
  check("cell: 文字を戻した 1 回目は小さめに開き、測り直しを決める", g1?.body?.diag?.learn === "truncated" && g1.spec.width <= base.spec.width, rows.join(" / "));
  check("cell: 2 回目は 960 × 600 で測り直し、大きい側へ置き換える", px(g2) === "960x600" && g2.body.diag?.learn === "relearned", rows.join(" / "));
  check("cell: 3 回目から 1772 × 1040 に戻り、繰り返しても変わらない", px(g3) === "1772x1040" && px(g4) === "1772x1040", rows.join(" / "));

  H.panes = [t1, { pane: "p4", terminal: "m1/t4", tab: "tab1" }];
  H.sizes.set("t1", { cols: 116, rows: 68 });
  const h1 = await open("左右1", "ca");
  const h2 = await open("左右2", "cb");
  check("cell: 左右に割っても 1772 × 1040 のまま", px(h1) === "1772x1040" && px(h2) === "1772x1040", rows.join(" / "));
  console.log(`info cell: ${rows.join(" / ")}`);
}

// px は、開いた結果 r の窓の画素を "幅x高さ" にする。
const px = (r) => (r?.spec ? `${r.spec.width}x${r.spec.height}` : "なし");

// 25. 全画面のタブを 1 回見た後は、覚えた画面の桁と行（238 × 68）で、左右と上下に割ったタブからも全画面と同じ 1772 × 1040 で開く（#473 の
//     PR #475 の差し戻し）。割ったタブの相手のペイン（t4）は vi-imitation でなく、mod はその桁と行を知らない（diag.tab に入らない）。
//     window() の maximized が変わったら覚えた値を捨て、割ったタブからは小さい側（960 × 1040）で開き、それを繰り返しても変わらない。
async function caseSizeRemembered() {
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, window: () => ({ maximized: true, fullscreen: false }) });
  const t1 = { pane: "p1", terminal: "m1/t1", tab: "tab1" };
  const t4 = { pane: "p4", terminal: "m1/t4", tab: "tab1" };
  H.panes = [t1];
  await start();
  await showFrom("t1", "r0", "t9"); // 1 桁と 1 行を覚える
  const full = await showFrom("t1", "r1", "t9");
  check("remember: 全画面は 1772 × 1040", px(full) === "1772x1040", JSON.stringify(full?.body?.diag?.size));
  H.panes = [t1, t4];
  const rs = [];
  for (const [name, id, size] of [
    ["左右", "lr", { cols: 116, rows: 68 }],
    ["上下", "ud", { cols: 238, rows: 33 }],
  ]) {
    H.sizes.set("t1", size);
    const a = await showFrom("t1", `${id}1`, "t9");
    const b = await showFrom("t1", `${id}2`, "t9");
    rs.push([name, a, b]);
    check(`remember ${name}: 全画面と同じ 1772 × 1040 で、繰り返しても変わらない`, px(a) === "1772x1040" && px(b) === "1772x1040", JSON.stringify([px(a), px(b), a?.body?.diag?.size]));
    check(`remember ${name}: 覚えた画面で決める`, a?.body?.diag?.size?.scr?.from === "memory" && a.body.diag.size.scr.c === 238 && a.body.diag.size.scr.r === 68, JSON.stringify(a?.body?.diag?.size));
    check(`remember ${name}: 相手のペインの桁と行は知らない`, !(a?.body?.diag?.tab ?? []).some((x) => x.t === "m1/t4"), JSON.stringify(a?.body?.diag?.tab));
    check(`remember ${name}: 本当のタブの領域を超えない`, a?.spec && a.spec.width <= 238 * CELL.w && a.spec.height <= 68 * CELL.h, px(a));
  }
  // herdr app の窓の最大化をやめた（maximized が変わった）。覚えた値を捨て、左右に割った t1 だけで見積もる。
  H.window = () => ({ maximized: false, fullscreen: false });
  H.sizes.set("t1", { cols: 116, rows: 68 });
  const m1 = await showFrom("t1", "m1", "t9");
  const m2 = await showFrom("t1", "m2", "t9");
  check(
    "remember: maximized が変わったら覚えた値を捨て、小さい側で開き、繰り返しても変わらない",
    px(m1) === "960x1040" && px(m2) === "960x1040" && m1.body.diag?.size?.scr?.drop === "mode" && !m2.body.diag?.size?.scr?.drop,
    JSON.stringify([px(m1), px(m2), m1?.body?.diag?.size, m2?.body?.diag?.size]),
  );
}

// 26. 覚えた画面の値で開いた窓が herdr app に切り詰められたら（窓の端末の桁と行が見積もりより明らかに少ない）、覚えた値を捨て、
//     次の窓を 960 × 600 で開いて 1 桁と 1 行を測り直し、その次からは元の端末だけで見積もる（3 つに割ったタブでは、画面が小さくなった
//     ことを桁と行から決められない場面）。1 桁と 1 行は、切り詰めで測った大きい値に置き換えない。
async function caseSizeTruncated() {
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS });
  const t1 = { pane: "p1", terminal: "m1/t1", tab: "tab1" };
  H.panes = [t1];
  await start();
  await showFrom("t1", "u0", "t9");
  const full = await showFrom("t1", "u1", "t9");
  check("truncated: 全画面は 1772 × 1040", px(full) === "1772x1040", JSON.stringify(full?.body?.diag?.size));
  // herdr app の窓を、maximized を変えずに 1400 × 1100 に小さくした。t1 は 3 つに割ったタブの 116 × 68 である。
  H.panes = [t1, { pane: "p4", terminal: "m1/t4", tab: "tab1" }, { pane: "p5", terminal: "m1/t5", tab: "tab1" }];
  H.sizes.set("t1", { cols: 116, rows: 68 });
  H.cellPx = { ...CELL, maxW: 1400, maxH: 1100 };
  const cut = await showFrom("t1", "u2", "t9");
  check("truncated: 覚えた値で開いた窓が切り詰められたと分かる", px(cut) === "1772x1040" && cut.body.diag?.learn === "truncated", JSON.stringify([px(cut), cut?.body?.diag]));
  const p = await showFrom("t1", "u3", "t9");
  check("truncated: 次の窓は 960 × 600 で測り直し、1 桁と 1 行は変えない", px(p) === "960x600" && p.body.diag?.size?.why === "probe" && p.body.diag?.learn === "kept", JSON.stringify(p?.body?.diag));
  const a = await showFrom("t1", "u4", "t9");
  const b = await showFrom("t1", "u5", "t9");
  check(
    "truncated: その次からは元の端末だけで見積もり、herdr app の窓に収まり、繰り返しても変わらない",
    px(a) === "960x1040" && px(b) === "960x1040" && a.body.diag?.learn === "kept" && a.spec.width <= 1400 && a.spec.height <= 1100,
    JSON.stringify([px(a), px(b), a?.body?.diag?.size, a?.body?.diag?.learn]),
  );
}

// 27. 2 つに割ったタブのまま、herdr app の窓を横だけ、または縦だけ小さくしたとき（PR #475 のレビューの必須 1 の入力の列）。
//     窓を最大化していない（window() の maximized は変わらない）。herdr app は窓を切り詰めない（描かないだけ）とする。
//     相手のペイン t4 は vi-imitation でないが、窓を出した後の hc get（refreshTab）で桁と行を取り直せるとする。
//     - 左右: 全画面 238 × 68 → 左右に割る（116 × 68 が 2 つ）は 1772 × 1040 のまま → 横を 160 桁に狭める（78 × 68 が 2 つ）と、
//       1 回目は覚えた値で 1772 × 1040（古い値）、2 回目から並びの和（156 × 68）で 1161 × 1040 に収まり、繰り返しても変わらない
//     - 上下: 全画面 → 上下に割る（238 × 33 と 238 × 34）→ 縦を 40 行に縮める（238 × 20 が 2 つ）と、2 回目から 238 × 40 で 1772 × 612
async function caseSizeNarrowed() {
  for (const [name, split, narrow, area, want] of [
    ["左右", [{ cols: 116, rows: 68 }, { cols: 116, rows: 68 }], [{ cols: 78, rows: 68 }, { cols: 78, rows: 68 }], { w: 160 * 8, h: 68 * 19 }, "1161x1040"],
    ["上下", [{ cols: 238, rows: 33 }, { cols: 238, rows: 34 }], [{ cols: 238, rows: 20 }, { cols: 238, rows: 20 }], { w: 238 * 8, h: 40 * 19 }, "1772x612"],
  ]) {
    reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, window: NOMAX });
    const t1 = { pane: "p1", terminal: "m1/t1", tab: "tab1" };
    H.panes = [t1];
    await start();
    const rows = [];
    const open = async (label, id) => {
      const r = await showFrom("t1", id, "t9");
      rows.push(`${label} ${px(r)} ${r?.body?.diag?.size?.scr?.from ?? r?.body?.diag?.size?.why} ${r?.body?.diag?.learn}`);
      return r;
    };
    await open("初回", "n0");
    await open("全画面", "n1");
    H.panes = [t1, { pane: "p4", terminal: "m1/t4", tab: "tab1" }];
    H.sizes.set("t1", split[0]);
    H.sizes.set("t4", split[1]);
    const a1 = await open("割る1", "n2");
    const a2 = await open("割る2", "n3");
    check(`narrow ${name}: 割っても全画面と同じ 1772 × 1040`, px(a1) === "1772x1040" && px(a2) === "1772x1040", rows.join(" / "));
    H.sizes.set("t1", narrow[0]);
    H.sizes.set("t4", narrow[1]);
    const b1 = await open("狭める1", "n4");
    const b2 = await open("狭める2", "n5");
    const b3 = await open("狭める3", "n6");
    check(`narrow ${name}: 狭めた 1 回目は覚えた値で開く（古い値で開くのは 1 回）`, px(b1) === px(a1), rows.join(" / "));
    check(
      `narrow ${name}: 2 回目から並びの和で ${want} に収まり、繰り返しても変わらない`,
      px(b2) === want && px(b3) === want && b2.spec.width <= area.w && b2.spec.height <= area.h && b2.body.diag?.size?.scr?.from === "split",
      rows.join(" / "),
    );
    console.log(`info narrow ${name}: ${rows.join(" / ")}`);
  }
}

// 30. 窓の中の余りを変えても、開くたびに大きさが変わらない（PR #475 の再レビューの必須）。どの組も、960 × 600 の窓で実物の記録と同じ
//     116 × 30 になる。全画面（238 × 68）から 5 回、左右に割ったタブ（116 × 68 と 121 × 68。どちらも vi-imitation）から 3 回開く。
//     測りが 2 つそろって式を求め直す（fitted）のは 2 回目の窓なので、全画面の 3 回目から大きさが変わらないこと、左右の 3 回が同じこと、
//     3 回目からの窓が偽のタブの領域（238 × 1 桁、68 × 1 行）を超えないこと、測り直し（probe）と unstable にならないことを見る。
//     組ごとに別の確かめ（casePadVariants/<組の番号>）にして、並べて流せるようにする（#479）。
const PAD_VARIANTS = [
  ["余白 0", { w: 8.27, h: 19.1, padW: 0, padH: 0 }],
  ["既定", { ...CELL }],
  ["横 100", { w: 7.4, h: 19, padW: 100, padH: 4 }],
  ["縦 60", { w: 8, h: 17, padW: 32, padH: 60 }],
  ["横 148", { w: 7, h: 19, padW: 148, padH: 4 }],
  ["縦 85", { w: 8, h: 16, padW: 32, padH: 85 }],
];

async function casePadVariants(variants = PAD_VARIANTS) {
  for (const [name, cp] of variants) {
    reset({ cellPx: cp, sizes: { t1: { cols: 238, rows: 68 }, t2: { cols: 121, rows: 68 } }, hcMs: SIZE_HC_MS, window: NOMAX });
    const t1 = { pane: "p1", terminal: "m1/t1", tab: "tab1" };
    H.panes = [t1];
    await start();
    const rs = [];
    for (let i = 0; i < 5; i++) rs.push(await showFrom("t1", `v${i}`, "t9"));
    H.panes = [t1, { pane: "p2", terminal: "m1/t2", tab: "tab1" }];
    H.sizes.set("t1", { cols: 116, rows: 68 });
    ask("t2", "h2", { op: "hello" });
    await waitReply("t2", "h2", 3000);
    await sleep(600);
    const ls = [];
    for (let i = 0; i < 3; i++) ls.push(await showFrom("t1", `w${i}`, "t9"));
    const area = { w: 238 * cp.w, h: 68 * cp.h };
    const all = [...rs, ...ls];
    const line = all.map((r) => `${px(r)} ${r?.body?.diag?.size?.why}/${r?.body?.diag?.learn}`).join(" / ");
    console.log(`info pad ${name}: ${line}`);
    check(`pad ${name}: 全画面の 3 回目から変わらない`, rs.slice(2).every((r) => px(r) === px(rs[2])), line);
    check(`pad ${name}: 左右の 3 回が同じ`, ls.every((r) => px(r) === px(ls[0])), line);
    // 2 回目の窓は、測りが 1 つ（仮の余り）の式で開くので、横の余りが大きい組（横 100、横 148）では領域を超える（1 回だけ。PR に書いた）。
    const settled = [...rs.slice(2), ...ls];
    check(`pad ${name}: 3 回目から偽のタブの領域を超えない`, settled.every((r) => r?.spec && r.spec.width <= area.w && r.spec.height <= area.h), `${line}、領域 ${area.w}x${area.h}`);
    check(
      `pad ${name}: 測り直しと unstable にならない`,
      all.slice(1).every((r) => !["probe", "unstable"].includes(r?.body?.diag?.size?.why) && !["shrunk", "truncated", "unstable"].includes(r?.body?.diag?.learn)),
      line,
    );
  }
}

// 31. 測り直しが続けて PROBE_MAX（2）回起きたら、それ以上は測り直さずに 960 × 600 で開き続け、diag に unstable を残す（最後の守り）。
//     herdr app が窓を 1200 × 700 に切り詰め、3 つに割ったタブ（116 × 68）から開くと、測り直しの後の見積もり（960 × 1040）も切り詰められる。
async function caseSizeUnstable() {
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, window: NOMAX });
  const t1 = { pane: "p1", terminal: "m1/t1", tab: "tab1" };
  H.panes = [t1];
  await start();
  await showFrom("t1", "x0", "t9");
  await showFrom("t1", "x1", "t9");
  H.panes = [t1, { pane: "p4", terminal: "m1/t4", tab: "tab1" }, { pane: "p5", terminal: "m1/t5", tab: "tab1" }];
  H.sizes.set("t1", { cols: 116, rows: 68 });
  H.cellPx = { ...CELL, maxW: 1200, maxH: 700 };
  const rs = [];
  for (let i = 2; i < 8; i++) rs.push(await showFrom("t1", `x${i}`, "t9"));
  const line = rs.map((r) => `${px(r)} ${r?.body?.diag?.size?.why}/${r?.body?.diag?.learn}`).join(" / ");
  console.log(`info unstable: ${line}`);
  const k = rs.findIndex((r) => r?.body?.diag?.learn === "unstable");
  check("unstable: 測り直しが 2 回続くと unstable になる", k >= 0 && k <= 3, line);
  check(
    "unstable: その後は 960 × 600 で開き続ける",
    k >= 0 && rs.slice(k + 1).every((r) => px(r) === "960x600" && r.body.diag?.size?.why === "unstable"),
    line,
  );
}

// 28. 上限（見積もった画面の 0.95 倍）。幅と高さ 100% の依頼は、見積もった画面（1969 × 1301）でなく 1871 × 1236 で開く（PR #475 のレビューの推奨 1）。
async function caseSizeFit() {
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS });
  H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
  await start();
  await showFrom("t1", "f0", "t9");
  const r = await showFrom("t1", "f1", "t9", { w: 100, h: 100 });
  const size = r?.body?.diag?.size;
  check("fit: 100% は上限の 1871 × 1236", px(r) === "1871x1236" && size?.clamp?.w === "max" && size?.clamp?.h === "max", JSON.stringify([px(r), size]));
}

// 29. 窓を出した後に同じタブの端末の桁と行を取り直す hc get（refreshTab）は、結果を書いた後に動き、次の依頼の引き受けを遅らせない
//     （#470 で外した順番待ちを戻さない）。hc の 1 回を 80 ms にし、取り直しの hc get の途中に次の依頼を書く。
async function caseRefreshNotBlocking() {
  reset({ cellPx: CELL, sizes: { t1: { cols: 116, rows: 68 }, t2: { cols: 116, rows: 68 } }, hcMs: SIZE_HC_MS });
  H.panes = [
    { pane: "p1", terminal: "m1/t1", tab: "tab1" },
    { pane: "p2", terminal: "m1/t2", tab: "tab1" },
  ];
  await start();
  const t0 = ask("t1", "q1", { op: "popup_show", terminal: "m1/t9", width: 90, height: 80 });
  const r1 = await waitReply("t1", "q1", 3000);
  check("refresh: 結果が返る", r1 !== null, "3 秒待っても結果が無い");
  if (r1 === null) return;
  const before = modCalls(t0, H.replies.get("q1")).filter((c) => c.args[0] === "get");
  check("refresh: 結果までに hc get を打たない", before.length === 0, JSON.stringify(before.map(callName)));
  // 結果の hc label が戻り（片道）、取り直しの hc get（1 往復 120 ms）が動いている間。知らせの待ちを掛け直すのを待つ長さは、
  // caseTraceFlushNotWaited と同じ 60 ms にする。
  await sleep(60);
  const t1 = ask("t1", "q2", { op: "hello" });
  const r2 = await waitReply("t1", "q2", 3000);
  check("refresh: 次の依頼の結果が返る", r2 !== null, "3 秒待っても結果が無い");
  const gets = H.calls.filter((c) => c.on === "m1" && c.args[0] === "get" && c.args[1] === "t2");
  check("refresh: 同じタブの t2 を hc get で 1 回取り直す", gets.length === 1 && gets[0].start <= t1, JSON.stringify(gets));
  const claims = claimsOf("q2");
  const rtt = 2 * ONE_WAY_MS + SIZE_HC_MS;
  const d = claims.length ? claims[0].start - t1 : null;
  console.log(`info refresh: 次の依頼を書いてから引き受けの hc label の始まりまで ${d} ms（1 往復は ${rtt} ms）`);
  check("refresh: 取り直しの途中でも、次の依頼の引き受けは 1 往復より前に始まる", d !== null && d < rtt, `${d} ms`);
  await endWindow("t9");
}

// bandNode は、レイアウトに置かれたこの mod の帯の節を、高さ px で返す（mod.json の place が bottom、size が 22。#619 からは、使い方の
// 手順で利用者が複製したレイアウトに置く 0 px のブロックもある）。
function bandNode(px = 22) {
  return { id: "vi-imitation", type: "block", size: { px }, content: { mod: "vi-imitation" } };
}

// appLayout は、AGENTS.md の既定のレイアウトに似た偽の layout() の値を返す（#477）。side はサイドバーの側（"left" か "right"）、sidebar は
// その幅（px。畳むと 44）、hidden はサイドバーを隠すか、band はこの mod の帯の置き場所（"root" 根の column の最後、"work" 端末の領域の
// column の最後、"none" 置かない）、bandH は帯の高さ（px）、flex はサイドバーを size.weight にする（伸びる兄弟）かである。
// gap と divider はサイドバーと端末の領域を並べる row の子の間の幅、pad は根の padding、stack は端末の領域の column を、端末の領域を
// もう 1 つ持つ描かれない子と並べた stack（active が端末の領域の側）に入れるかである（PR #478 のレビューの推奨 3）。
function appLayout({ side = "left", sidebar = 240, hidden = false, band = "root", bandH = 22, flex = false, gap = 0, divider = 1, pad = 0, stack = false } = {}) {
  const BAND = bandNode(bandH);
  const sb = {
    id: "sidebar",
    type: "column",
    size: flex ? { weight: 1 } : { px: sidebar },
    min: 40,
    max: 480,
    divider: { width: 1, color: "border" },
    ...(hidden ? { hidden: true } : {}),
    children: [
      { id: "spaces", type: "block", content: { mod: "spaces" } },
      { id: "agents", type: "block", content: { mod: "agents" } },
    ],
  };
  const work = {
    id: "work",
    type: "column",
    children: [
      { id: "tabs", type: "block", size: { px: 30 }, content: { mod: "tabs" } },
      { id: "main", type: "block", content: { tab: "active", pane: { gap: 6, radius: 6 } } },
      ...(band === "work" ? [BAND] : []),
    ],
  };
  const mid = stack
    ? {
        id: "deck",
        type: "stack",
        active: "work",
        children: [{ id: "other", type: "column", children: [{ id: "main2", type: "block", content: { tab: "active" } }] }, work],
      }
    : work;
  const row = { id: band === "root" ? "body" : "root", type: "row", gap, divider: { width: divider, color: "border" }, children: side === "left" ? [sb, mid] : [mid, sb] };
  const root = band === "root" ? { id: "root", type: "column", children: [row, BAND] } : row;
  if (pad) root.padding = pad;
  return root;
}

// appGeo は、appLayout と同じ引数の偽の herdr app の窓全体の大きさ（W × H。window px）と、端末の領域の中心（cx、cy）と大きさ、帯の根の
// 要素の幅を返す。端末の領域は、端末 cols × 68 が入る cols × 1 桁と 68 × 1 行の画素である（cell。既定は CELL で、全画面の 238 × 68）。
// z は zoom で、レイアウトの px に掛ける。
function appGeo({ side = "left", sidebar = 240, hidden = false, band = "root", bandH = 22, gap = 0, divider = 1, pad = 0, cols = 238, cell = CELL, z = 1 } = {}) {
  const areaW = cols * cell.w;
  const areaH = 68 * cell.h;
  const sideW = hidden ? 0 : (sidebar + gap + divider) * z;
  const p = pad * z;
  const W = 2 * p + areaW + sideW;
  const Hh = 2 * p + 30 * z + areaH + (band === "none" ? 0 : bandH * z);
  const l = p + (side === "left" ? sideW : 0);
  return { W, H: Hh, cx: l + areaW / 2, cy: p + 30 * z + areaH / 2, areaW, areaH, bandW: band === "work" ? areaW : W - 2 * p };
}

// bandSize は、mod m の帯を描かせ（render）、根の要素の on_size_change に大きさ w × h を知らせる（herdr app が帯を置いた後と同じ）。
function bandSize(m, w, h) {
  H.sizeCbs = [];
  m.render({});
  for (const f of H.sizeCbs) f({ width: w, height: h }, {});
  return H.sizeCbs.length;
}

// BAND_INK は、帯の写しが呼んではいけない要素の関数（文字と背景を描くもの）である（#619）。
const BAND_INK = ["child", "children", "bg", "text_color", "text_size", "border_color", "border_1"];

// bandDrawn は、mod m の帯を描かせ（render）、要素の鎖で呼ばれた関数の名前の列を返す。
function bandDrawn(m) {
  H.drawn = [];
  m.render({});
  return H.drawn.map(([k]) => k);
}

// centerOff は、開いた結果 r の窓の中心と、geo の端末の領域の中心との差 { dx, dy } を返す。at が無ければ null を返す。
function centerOff(r, geo) {
  const at = r?.spec?.at;
  if (!at) return null;
  return { dx: Math.abs(at.x + r.spec.width / 2 - geo.cx), dy: Math.abs(at.y + r.spec.height / 2 - geo.cy) };
}

// inWindow は、開いた結果 r の窓が、geo の herdr app の窓の中に収まるかを返す。
const inWindow = (r, geo) => r.spec.at.x >= 0 && r.spec.at.y >= 0 && r.spec.at.x + r.spec.width <= geo.W && r.spec.at.y + r.spec.height <= geo.H;

// 30. 窓を端末の領域（content.tab が "active" のブロック）の中央に置く（#477）。サイドバーが左、右、隠れている、畳まれている（44 px）、
//     帯が根の column にある場合と端末の領域の column にある場合と、端末の領域の column にある帯の高さが 0 の場合（#619。使い方の手順で
//     複製したレイアウトに置くブロック）で、全画面の t1 から 3 回開く。
//     - 最初の窓（1 桁と 1 行を覚える前の 960 × 600）は、窓全体の高さを決められないので at を渡さない（why が no-size）
//     - 2 回目からは at を渡し、窓の中心が端末の領域の中心になる。横は帯の大きさから決め（band。差 2 px まで）、縦は見積もった画面から
//       決める（estimate。見積もりの 1 行の大きすぎる分の半分の 4.5 px を含め、差 6 px まで）
//     - 窓は herdr app の窓の外へ出ない。同じ状態なら何回開いても同じ位置になる
//     - 依頼から結果までの呼び出しは 4 つのままで、窓を出すまでの長さは、layout() が null の（at を決めない）ときと比べて伸びない
//     - 材料に、決めた at、決め方、木の要約、帯の大きさ、zoom が入る
async function casePosCentered() {
  // 比べる基準: layout() が null（#477 より前と同じく at を渡さない）。
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS });
  H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
  await start();
  const base = [];
  for (let i = 0; i < 3; i++) base.push(await showFrom("t1", `b${i}`, "t9"));
  check("pos 基準: layout() が null なら at を渡さない", base.every((r) => r?.spec && r.spec.at === undefined && r.body.diag?.pos?.why === "layout-shape"), JSON.stringify(base.map((r) => r?.body?.diag?.pos)));
  const baseMs = base.map((r) => r?.openMs ?? Infinity);
  for (const [name, o] of [
    ["左", { side: "left" }],
    ["右", { side: "right" }],
    ["隠す", { hidden: true }],
    ["畳む", { sidebar: 44 }],
    ["帯が端末の領域の下", { band: "work" }],
    ["右で帯が端末の領域の下", { side: "right", band: "work" }],
    ["帯の高さが 0", { bandH: 0 }],
    ["帯が端末の領域の下で高さが 0", { band: "work", bandH: 0 }],
  ]) {
    const geo = appGeo(o);
    reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, layout: () => appLayout(o) });
    H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
    const m = await start();
    const n = bandSize(m, geo.bandW, o.bandH ?? 22);
    const rs = [];
    for (let i = 0; i < 3; i++) rs.push(await showFrom("t1", `c${i}`, "t9"));
    const tag = `pos ${name}`;
    if (rs.some((r) => !r?.spec || !r.closed)) {
      check(`${tag}: 3 回開いて閉じる`, false, JSON.stringify(rs.map((r) => r && { spec: r.spec, closed: r.closed })));
      continue;
    }
    check(`${tag}: 帯の根の要素に on_size_change を 1 つ付ける`, n === 1, `${n} 個`);
    const [first, ...rest] = rs;
    check(
      `${tag}: 最初の窓は高さを決められず at を渡さない`,
      first.spec.at === undefined && first.body.diag?.pos?.why === "no-size" && first.body.diag?.pos?.how?.w === "band",
      JSON.stringify(first.body.diag?.pos),
    );
    const offs = rest.map((r) => centerOff(r, geo));
    check(
      `${tag}: 2 回目から窓の中心が端末の領域の中心（横 2 px、縦 6 px まで）`,
      offs.every((d) => d && d.dx <= 2 && d.dy <= 6),
      `${JSON.stringify(offs)} ${JSON.stringify(rest.map((r) => r.spec.at))} ${JSON.stringify(rest[0].body.diag?.pos)}`,
    );
    check(`${tag}: 横は帯、縦は見積もりから決める`, rest.every((r) => r.body.diag?.pos?.how?.w === "band" && r.body.diag?.pos?.how?.h === "estimate"), JSON.stringify(rest[0].body.diag?.pos));
    check(`${tag}: herdr app の窓の外へ出ない`, rest.every((r) => inWindow(r, geo)), `${JSON.stringify(rest.map((r) => r.spec.at))}、窓 ${geo.W}x${geo.H}`);
    check(`${tag}: 同じ状態なら同じ位置`, JSON.stringify(rest[0].spec.at) === JSON.stringify(rest[1].spec.at) && px(rest[0]) === px(rest[1]), JSON.stringify(rest.map((r) => r.spec.at)));
    check(`${tag}: 呼び出しは 4 つのまま`, rs.every((r) => inOrder(r.names)), JSON.stringify(rs.map((r) => r.names)));
    // at を決める 2 回目と 3 回目の短い方を、基準の 2 回目と 3 回目の短い方と比べる。at を決めるために hc を打てば、どの回も 1 往復
    // （120 ms）伸びる。1 回ずつ比べると、負荷で 1 回だけ遅れた回（2026-12-01 に、手元の CPU の負荷の下で 10 回に 1 回、171 ms と基準の
    // 144 ms）で落ちる（#479）。
    const ms = rs.map((r) => r.openMs);
    const fast = (a) => Math.min(...a.slice(1));
    check(`${tag}: 窓を出すまでの長さが、at を決めないときより伸びない`, fast(ms) - fast(baseMs) < ONE_WAY_MS, `${JSON.stringify(ms)} ms（基準 ${JSON.stringify(baseMs)} ms）`);
    const d = rest[0].body.diag;
    check(
      `${tag}: 材料に at、木の要約、帯の大きさ、zoom が入る`,
      JSON.stringify(d?.pos?.at) === JSON.stringify(rest[0].spec.at) &&
        typeof d?.tree === "string" &&
        d.tree.includes(`sidebar:column,${o.sidebar ?? 240}px`) &&
        d.tree.includes("mod=vi-imitation") &&
        d.tree.includes("main:block,tab") &&
        d?.pos?.band?.w === geo.bandW &&
        d?.pos?.zoom === 1,
      JSON.stringify(d),
    );
    console.log(`info ${tag}: ${px(rest[0])} at ${JSON.stringify(rest[0].spec.at)}、中心の差 ${JSON.stringify(offs[0])}、依頼から窓まで ${JSON.stringify(ms)} ms`);
  }
}

// 31. 帯の大きさが分からない（帯をレイアウトに置いていない）ときは、横も見積もった画面から決める。見積もりの 1 桁の大きすぎる分の半分
//     （(1969 − 1904) / 2 ≒ 32 px）までずれるが、at を渡し、herdr app の窓の外へ出さない。
//     文字を小さくした後の測り直しの窓（probe の 960 × 600）にも at を渡し、横は帯から決めて端末の領域の中央に置く。
async function casePosEstimateAndProbe() {
  // サイドバーが右なら、窓の右端は見積もった画面の 1 / 1.05 に収まり、横も見積もりで渡す。
  const o = { band: "none", side: "right" };
  const geo = appGeo(o);
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, layout: () => appLayout(o) });
  H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
  await start();
  await showFrom("t1", "e0", "t9");
  const r = await showFrom("t1", "e1", "t9");
  const pos = r?.body?.diag?.pos;
  const tol = Math.abs((pos?.est?.w ?? Infinity) - geo.areaW) / 2 + 2;
  const off = centerOff(r, geo);
  check("pos 見積もり: 帯が無ければ横も見積もりから決める", pos?.how?.w === "estimate" && pos?.how?.h === "estimate" && pos?.bands === 0, JSON.stringify(pos));
  check("pos 見積もり: 見積もりのずれの半分までで中央に置き、窓の外へ出さない", off && off.dx <= tol && off.dy <= 6 && inWindow(r, geo), `${JSON.stringify(off)}（横の許し ${tol}）`);
  console.log(`info pos 見積もり: at ${JSON.stringify(r?.spec?.at)}、中心の差 ${JSON.stringify(off)}`);

  // サイドバーが左（240 px）なら、窓の右端（241 + 見積もりの中央）が見積もった画面の 1 / 1.05 を超えるので渡さない（est-margin）。
  const oL = { band: "none", side: "left" };
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, layout: () => appLayout(oL) });
  H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
  await start();
  await showFrom("t1", "l0", "t9");
  const rl = await showFrom("t1", "l1", "t9");
  check("pos 見積もり: 左のサイドバーで帯が無ければ渡さない（est-margin）", rl?.spec && rl.spec.at === undefined && rl.body.diag?.pos?.why === "est-margin", JSON.stringify(rl?.body?.diag?.pos));

  // 帯をレイアウトに置いていても、知らされた大きさが数でなければ覚えず、横も見積もりから決める。
  const o1 = { side: "right" };
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, layout: () => appLayout(o1) });
  H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
  const m1 = await start();
  bandSize(m1, "wide", Number.NaN);
  await showFrom("t1", "n0", "t9");
  const nb = await showFrom("t1", "n1", "t9");
  check(
    "pos 見積もり: 帯の大きさが数でなければ覚えず、見積もりで at を渡す",
    nb?.spec?.at && nb.body.diag?.pos?.band === null && nb.body.diag?.pos?.how?.w === "estimate" && inWindow(nb, appGeo(o1)),
    JSON.stringify(nb?.body?.diag?.pos),
  );

  // 帯のある左のサイドバーで、文字を小さくした後の測り直しの窓（caseSizeCellChanges と同じ列）。
  const o2 = { side: "left" };
  const geo2 = appGeo(o2);
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, window: NOMAX, layout: () => appLayout(o2) });
  H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
  const m = await start();
  bandSize(m, geo2.bandW, 22);
  await showFrom("t1", "q0", "t9");
  await showFrom("t1", "q1", "t9");
  H.cellPx = { w: 6, h: 14, padW: CELL.padW, padH: CELL.padH };
  H.sizes.set("t1", { cols: 317, rows: 92 });
  await showFrom("t1", "q2", "t9");
  const p = await showFrom("t1", "q3", "t9");
  const poff = centerOff(p, geo2);
  check(
    "pos 測り直し: 960 × 600 の測り直しの窓にも at を渡し、横は端末の領域の中央",
    px(p) === "960x600" && p.body.diag?.size?.why === "probe" && poff && poff.dx <= 2 && inWindow(p, geo2),
    `${px(p)} ${JSON.stringify(p?.body?.diag?.size?.why)} ${JSON.stringify(poff)} ${JSON.stringify(p?.body?.diag?.pos)}`,
  );
}

// 32. 位置を決める材料がそろわない、値がおかしいときは、at を渡さず窓を開き、結果も返す（#477）。
//     layout() が投げる、Promise を返す、形が違う（type の無いオブジェクト、文字列）、端末の領域が無い、2 つある、経路の横に伸びる兄弟がある、
//     木の節の getter が投げる、帯の大きさが数でない（覚えない）、窓が herdr app の窓より大きい、のどれでも。
async function casePosFallback() {
  const throwing = appLayout();
  Object.defineProperty(throwing.children[0].children[1].children[1], "content", {
    get() {
      throw new Error("content getter");
    },
  });
  const twoAreas = appLayout();
  twoAreas.children[0].children[1].children.push({ id: "main2", type: "block", content: { tab: "active" } });
  const noArea = appLayout();
  noArea.children[0].children[1].children[1].content = { mod: "x" };
  for (const [what, layout, want, opts] of [
    [
      "投げる",
      () => {
        throw new Error("no layout");
      },
      "layout-throws",
    ],
    ["Promise", () => Promise.resolve(appLayout()), "layout-promise"],
    ["type の無いオブジェクト", () => ({ children: [] }), "layout-shape"],
    ["文字列", () => "root", "layout-shape"],
    ["端末の領域が無い", () => noArea, "no-area"],
    ["端末の領域が 2 つ", () => twoAreas, "many-areas"],
    ["伸びる兄弟", () => appLayout({ flex: true }), "flex-sibling"],
    ["getter が投げる", () => throwing, null],
    ["窓より大きい", () => appLayout(), "too-big", { band: { w: 900, h: 22 } }],
  ]) {
    reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, layout });
    H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
    const m = await start();
    const band = opts?.band ?? { w: appGeo().bandW, h: 22 };
    bandSize(m, band.w, band.h);
    await sleep(600);
    // 2 回目（1 桁と 1 行を覚えた後）も見る。
    const rs = [await showFrom("t1", "f0", "t9"), await showFrom("t1", "f1", "t9")];
    const tag = `pos ${what}`;
    check(`${tag}: 窓を開き、結果は誤りの無い窓の端末`, rs.every((r) => r?.spec && r.closed && !r.body?.error && r.body?.terminal === "t9"), JSON.stringify(rs.map((r) => r?.body)));
    check(`${tag}: at を渡さない`, rs.every((r) => r?.spec && !("at" in r.spec)), JSON.stringify(rs.map((r) => r?.spec?.at)));
    const p = rs[1]?.body?.diag?.pos;
    const ok = want === null ? typeof p?.error === "string" && p.error.includes("content getter") : p?.why === want && p?.at === null;
    check(`${tag}: 材料に理由がある`, ok, JSON.stringify(p));
    check(`${tag}: 窓の大きさは変わらない`, px(rs[1]) === "1772x1040", px(rs[1]));
  }
}

// 33. 材料の全体が DIAG_TOTAL（1500 字）を超えたら、panes と focused を先に外し、窓の置き場所の材料（pos）は残す（#477）。
async function casePosDiagCut() {
  const big = {};
  for (let i = 0; i < 16; i++) big[`k${i}`] = "x".repeat(60);
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, layout: () => appLayout() });
  H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1", ...big }];
  H.focused = { pane: "p1", terminal: "m1/t1", tab: "tab1", ...big };
  const m = await start();
  bandSize(m, appGeo().bandW, 22);
  await showFrom("t1", "d0", "t9");
  const r = await showFrom("t1", "d1", "t9");
  const d = r?.body?.diag;
  check(
    "pos cut: 長い材料は panes と focused から外し、pos と at を残す",
    d && JSON.stringify(d).length <= 1500 && Array.isArray(d.cut) && d.cut.includes("panes") && d.panes === undefined && d.pos?.at && JSON.stringify(d.pos.at) === JSON.stringify(r.spec.at),
    JSON.stringify(d),
  );
}

// fits は、開いた結果 r の窓が、at を渡さないか、W × H の herdr app の窓の中に収まるかを返す。
const fits = (r, W, Hh) => !!r?.spec && (r.spec.at === undefined || inWindow(r, { W, H: Hh }));

// 34. 見積もった画面が今の端末の領域より大きいときに、窓を herdr app の窓の外へ出さない（PR #478 のレビューの必須 1 の 2 つの場面）。
//     帯が木に無い場合と、根の column にある場合の両方で流す。
//     A. サイドバーを隠して（木も hidden）全画面の 268 × 68 から 2 回開き、サイドバーを出して（木も出す。herdr app の窓 2145 px）、
//        3 つに割ったタブ（79 × 68）から 3 回開く。見積もりは覚えた最大（memory）なので、at を渡さない（est-stale）
//     B. 木は既定のまま（サイドバー 240 を出している）で、実物はサイドバーを隠した（268 × 68、herdr app の窓 2144 px）か畳んだ（44 px）。
//        layout() がクリックを映さない場合で、窓は herdr app の窓の外へ出ない
async function casePosStale() {
  for (const band of ["none", "root"]) {
    const bh = band === "none" ? 0 : 22;
    let hidden = true;
    reset({ cellPx: CELL, sizes: { t1: { cols: 268, rows: 68 } }, hcMs: SIZE_HC_MS, window: NOMAX, layout: () => appLayout({ band, hidden }) });
    const t1 = { pane: "p1", terminal: "m1/t1", tab: "tab1" };
    H.panes = [t1];
    const m = await start();
    bandSize(m, 2144, 22);
    const a1 = [await showFrom("t1", "a0", "t9"), await showFrom("t1", "a1", "t9")];
    check(`pos stale A ${band}: サイドバーを隠した全画面で窓の外へ出ない`, a1.every((r) => fits(r, 2144, 30 + 1292 + bh)), JSON.stringify(a1.map((r) => [r?.spec?.at, px(r)])));
    hidden = false;
    bandSize(m, 2145, 22);
    H.panes = [t1, { pane: "p4", terminal: "m1/t4", tab: "tab1" }, { pane: "p5", terminal: "m1/t5", tab: "tab1" }];
    H.sizes.set("t1", { cols: 79, rows: 68 });
    const a2 = [];
    for (let i = 2; i < 5; i++) a2.push(await showFrom("t1", `a${i}`, "t9"));
    // 帯が無ければ at を渡さない（est-stale）。帯があれば横は実測、縦は覚えた値の見積もり（estimate-stale）で渡し、窓の外へ出ない。
    const a2ok =
      band === "none"
        ? a2.every((r) => r?.spec && r.spec.at === undefined && r.body.diag?.pos?.why === "est-stale" && r.body.diag?.size?.scr?.from === "memory")
        : a2.every((r) => r?.spec?.at && r.body.diag?.pos?.how?.h === "estimate-stale" && r.body.diag?.size?.scr?.from === "memory" && inWindow(r, { W: 2145, H: 30 + 1292 + bh }));
    check(
      `pos stale A ${band}: サイドバーを出して 3 つに割ったタブ（memory）から、${band === "none" ? "at を渡さない" : "窓の外へ出ない"}`,
      a2ok,
      JSON.stringify(a2.map((r) => [r?.spec?.at, px(r), r?.body?.diag?.pos?.why, r?.body?.diag?.pos?.how, r?.body?.diag?.size?.scr?.from])),
    );

    for (const [what, cols, sideW] of [
      ["隠した", 268, 0],
      ["畳んだ", 263, 45],
    ]) {
      reset({ cellPx: CELL, sizes: { t1: { cols, rows: 68 } }, hcMs: SIZE_HC_MS, window: NOMAX, layout: () => appLayout({ band }) });
      H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
      const W = cols * CELL.w + sideW;
      const mb = await start();
      bandSize(mb, W, 22);
      const rs = [];
      for (let i = 0; i < 3; i++) rs.push(await showFrom("t1", `b${i}`, "t9"));
      check(
        `pos stale B ${band}: 木に映らないサイドバーを${what}ときも窓の外へ出ない`,
        rs.every((r) => fits(r, W, 30 + 68 * CELL.h + bh)),
        `${JSON.stringify(rs.map((r) => [r?.spec?.at, px(r), r?.body?.diag?.pos?.why]))}、窓 ${W}`,
      );
    }
  }
}

// 35. 経路の横の gap と divider、根の padding、stack の active、zoom を数える（PR #478 のレビューの推奨 3）。帯で横を決める場面で、
//     窓の中心が端末の領域の中心（横 2 px まで、縦は見積もりのずれの半分 + 2 px まで）になる。
//     - gap 10 と divider 4（数えないと横が 7 px ずれる）
//     - 根の padding 8 と、帯が端末の領域の column にある（数えないと窓全体の幅が 16 px 小さく、横が 8 px ずれる）
//     - stack の active でない子にも端末の領域がある（active を見ないと端末の領域が 2 つになり、at を渡さない）
//     - zoom 1.5（1 桁と 1 行、帯の大きさは window px で 1.5 倍。zoom を掛けないと横が 60 px ずれる）
async function casePosLayoutParts() {
  const z15 = { w: CELL.w * 1.5, h: CELL.h * 1.5, padW: CELL.padW, padH: CELL.padH };
  for (const [name, o, g, zoom, cp] of [
    ["gap と divider", { gap: 10, divider: 4 }, { gap: 10, divider: 4 }, 1, CELL],
    ["padding", { pad: 8, band: "work" }, { pad: 8, band: "work" }, 1, CELL],
    ["stack", { stack: true }, {}, 1, CELL],
    ["zoom 1.5", {}, { z: 1.5, cell: z15 }, 1.5, z15],
  ]) {
    const geo = appGeo(g);
    reset({ cellPx: cp, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, layout: () => appLayout(o), settings: () => ({ zoom }) });
    H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
    const m = await start();
    bandSize(m, geo.bandW, 22 * zoom);
    await showFrom("t1", "g0", "t9");
    const r = await showFrom("t1", "g1", "t9");
    const pos = r?.body?.diag?.pos;
    const off = centerOff(r, geo);
    const tolY = Math.abs((pos?.est?.h ?? Infinity) - geo.areaH) / 2 + 2;
    check(
      `pos parts ${name}: 窓の中心が端末の領域の中心で、窓の外へ出ない`,
      off && off.dx <= 2 && off.dy <= tolY && pos?.how?.w === "band" && inWindow(r, geo),
      `${JSON.stringify(off)}（縦の許し ${tolY}） ${JSON.stringify(pos)}`,
    );
  }
}

// 36. 窓が端末の領域より広いときは、herdr app の窓の右端に収める（PR #478 のレビューの推奨 3）。端末の領域 100 桁（800 px）に、下限の
//     幅 960 の窓を開く。中央なら右へ 80 px はみ出すので、x は herdr app の窓の幅 − 960 になる。
async function casePosClampRight() {
  const o = { side: "left" };
  const geo = appGeo({ ...o, cols: 100 });
  reset({ cellPx: CELL, sizes: { t1: { cols: 100, rows: 68 } }, hcMs: SIZE_HC_MS, layout: () => appLayout(o) });
  H.panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }];
  const m = await start();
  bandSize(m, geo.bandW, 22);
  await showFrom("t1", "k0", "t9");
  const r = await showFrom("t1", "k1", "t9");
  check(
    "pos clamp: 端末の領域より広い窓は herdr app の窓の右端に収める",
    r?.spec?.at && r.spec.width === 960 && r.spec.at.x === geo.W - 960 && inWindow(r, geo),
    `${JSON.stringify(r?.spec?.at)} ${px(r)}、窓 ${geo.W}x${geo.H} ${JSON.stringify(r?.body?.diag?.pos)}`,
  );
}

// 37. 帯が木にあり、左右に割ったタブ（覚えた全画面の値で見積もる。scr.from が memory）から開くとき、横は帯の実測、縦は覚えた値の見積もり
//     （estimate-stale）で at を渡し、窓の中心が端末の領域の中心になる（オーケストレータの裁定。オーナーのいちばん多い場面）。
//     覚えた高さが古くて大きい（herdr app の窓を縦に縮めた。3 つに割ったタブ）ときも、窓の上の帯は herdr app の窓の中に残り、y は見積もった
//     高さで中央に置いた y より下がらない。
async function casePosSplitMemory() {
  const o = { side: "left" };
  const geo = appGeo(o);
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, window: NOMAX, layout: () => appLayout(o) });
  const t1 = { pane: "p1", terminal: "m1/t1", tab: "tab1" };
  H.panes = [t1];
  const m = await start();
  bandSize(m, geo.bandW, 22);
  await showFrom("t1", "s0", "t9");
  await showFrom("t1", "s1", "t9");
  H.panes = [t1, { pane: "p4", terminal: "m1/t4", tab: "tab1" }];
  H.sizes.set("t1", { cols: 116, rows: 68 });
  const rs = [await showFrom("t1", "s2", "t9"), await showFrom("t1", "s3", "t9")];
  const offs = rs.map((r) => centerOff(r, geo));
  const tolY = Math.abs((rs[0]?.body?.diag?.pos?.est?.h ?? Infinity) - geo.areaH) / 2 + 2;
  check(
    "pos memory: 左右に割ったタブ（memory）から、横は帯、縦は覚えた値の見積もりで端末の領域の中央に置く",
    rs.every((r, i) => r?.body?.diag?.size?.scr?.from === "memory" && r.body.diag?.pos?.how?.w === "band" && r.body.diag?.pos?.how?.h === "estimate-stale" && offs[i] && offs[i].dx <= 2 && offs[i].dy <= tolY && inWindow(r, geo)),
    `${JSON.stringify(offs)}（縦の許し ${tolY}） ${JSON.stringify(rs.map((r) => [r?.spec?.at, px(r), r?.body?.diag?.pos?.how, r?.body?.diag?.size?.scr?.from]))}`,
  );
  console.log(`info pos memory: ${px(rs[0])} at ${JSON.stringify(rs[0]?.spec?.at)}、中心の差 ${JSON.stringify(offs[0])}`);

  // herdr app の窓を縦に縮めた（端末の領域 40 行 = 760 px、herdr app の窓 812 px）。3 つに割ったタブなので覚えた 68 行のまま見積もる。
  const realH = 30 + 40 * CELL.h + 22;
  H.panes = [t1, { pane: "p4", terminal: "m1/t4", tab: "tab1" }, { pane: "p5", terminal: "m1/t5", tab: "tab1" }];
  H.sizes.set("t1", { cols: 79, rows: 40 });
  const r = await showFrom("t1", "s4", "t9");
  const at = r?.spec?.at;
  const est = r?.body?.diag?.pos?.est;
  const centered = est && r?.spec ? Math.round(30 + (est.h - r.spec.height) / 2) : null;
  check(
    "pos memory: 覚えた高さが古くて大きくても、窓の上の帯は herdr app の窓の中に残り、中央より下げない",
    at && r.body.diag?.pos?.how?.h === "estimate-stale" && at.y >= 30 && at.y + 26 <= realH && at.y <= Math.max(30, centered) && at.x >= 0 && at.x + r.spec.width <= geo.W,
    `${JSON.stringify(at)} ${px(r)}、herdr app の窓の高さ ${realH}、中央の y ${centered} ${JSON.stringify(r?.body?.diag?.pos)}`,
  );
}

// CASES は、確かめの名前と関数の一覧である。Go のテスト（TestHerdrAppModNode）は、--list で名前を読み、--case で 1 つずつ別の node で
// 並べて流す（#479。確かめはほぼ偽の herdr の待ちで、2026-12-01 の手元の計測では、全体の 277 秒のうち CPU を使ったのは約 2 秒だった）。
// 確かめは、それぞれ reset から始め、ほかの確かめの状態に頼らない。場面を足すときは、関数を書いてここに足す。
// 1 つの関数が場面を並べて長くなる（10 秒を超える）なら、場面ごとに分けて足す（casePadVariants のように、場面を引数で渡す）。
// claimAfterResult は、端末 t1 の依頼の結果を読んだ gap ms 後に t1 へ次の依頼を書き、書いた時刻 t0、引き受けの hc label の呼び出し claim、
// 結果を読んだ時刻 r1 と、t0 から結果までに始めた探索の hc ls と hc get（scans）を返す（#476）。opts は reset に渡す。
// opts.stale なら、始める前に t2 へほかの mod が引き受けた依頼を置く（PR #484 のレビューの必須 1 の (a)）。file は mod のファイルである。
async function claimAfterResult(opts, gap, id, file = "main.js") {
  reset({ shWake: true, ...opts });
  if (opts.stale) setLabels("t2", [`${REQ}o1=${JSON.stringify({ id: "o1", op: "hello" })}`, `${CLAIM}o1=other`, `${PENDING}=1`]);
  // opts.claimOnly なら、t1 に依頼の無いほかの mod の印だけを置く（PR #484 の再レビューの必須 1）。
  if (opts.claimOnly) setLabels("t1", [`${CLAIM}zz=other`]);
  await start(file);
  ask("t1", `${id}a`, { op: "hello" });
  if ((await waitReply("t1", `${id}a`, 3000)) === null) return null;
  if (gap > 0) await sleep(gap);
  const t0 = ask("t1", `${id}b`, { op: "hello" });
  const r1 = await waitReply("t1", `${id}b`, 5000);
  const claim = claimsOf(`${id}b`)[0] ?? null;
  const scans = H.calls.filter((c) => c.on === "m1" && (c.args[0] === "ls" || c.args[0] === "get") && c.start >= t0 && (r1 === null || c.start <= r1));
  return { t0, claim, r1, d: claim ? claim.start - t0 : null, scans };
}

// 38. 前の依頼の結果を読んだ直後（0、30、60 ms 後）に同じ端末へ書いた次の依頼も、150 ms 後に書いた依頼と同じく、知らせの待ちで気づき、
//     探索の hc ls と hc get を待たずに引き受ける（#476）。結果を書いてから知らせの待ちを掛け直すまでに書かれた依頼は変化の行に出ないので、
//     mod は処理し始めるときに次の待ちを先に始めておく（先回りの待ち）。
//     偽の hc events に hc の長さを掛けると、#476 より前の main.js では、0、30、60 ms 後の依頼は処理の後の探索（hc ls、hc get）に拾われる。
//     落ちる条件は呼び出しの並び（引き受けまでに hc ls と hc get を打たない）で決め、長さは負荷で揺れない幅（hc の 1 往復）で比べる。
//     間ごとに 2 回測って短い方を使う（負荷で 1 回だけ遅れた回で落とさない。#479）。
async function claimAfterResultCase(hcMs) {
  const rtt = 2 * ONE_WAY_MS + hcMs;
  const ds = [];
  for (const gap of [0, 30, 60, 150]) {
    const rs = [];
    for (let i = 0; i < 2; i++) rs.push(await claimAfterResult({ hcMs }, gap, `h${hcMs}g${gap}n${i}`));
    const tag = `after hc ${hcMs} ${gap} ms`;
    check(`${tag}: 結果が返る`, rs.every((r) => r?.r1 != null && r.claim), JSON.stringify(rs.map((r) => r && [r.d, r.r1])));
    check(
      `${tag}: 依頼から結果まで、探索の hc ls と hc get を打たない`,
      rs.every((r) => r && r.scans.length === 0),
      JSON.stringify(rs.map((r) => r?.scans)),
    );
    ds.push(Math.min(...rs.map((r) => r?.d ?? Infinity)));
  }
  console.log(`info after hc ${hcMs}: 結果の 0、30、60、150 ms 後の依頼の引き受けまで ${JSON.stringify(ds)} ms（1 往復は ${rtt} ms）`);
  check(`after hc ${hcMs}: どの間でも、引き受けまでの差は 1 往復より小さい`, Math.max(...ds) - Math.min(...ds) < rtt, `${JSON.stringify(ds)} ms`);
}

// 39. hc events の最初の行がどの形でも、結果の 0、30、60、150 ms 後の依頼の引き受けは、先回りの待ちを使わない基準の mod（main_base.js。
//     #476 より前と同じく、待ちを掛け直して処理の後に探索を起こす）より遅くならない（PR #484 のレビューの必須 1）。
//     形は、想定の形（labels）、ラベルが無くほかの mod の印が残る端末がある形（nolabels-stale）、--label で絞らない形（unfiltered、
//     unfiltered-nolabels）、最初の行が無い形（none）である。本物の最初の行の形は確かめていない。
//     間ごとに基準と交互に 2 回ずつ測って短い方を比べ、探索のタイマーの刻み（50 ms）と片道（20 ms）までの差は許す（探索を起こしてから
//     始まるまでは刻みに合わせて揺れる。負荷の下で、同じ動きの基準との差が 30〜45 ms 出た）。PR #484 の 1 回目の版（今の様子で処理する形）では、
//     nolabels-stale の 150 ms 後と unfiltered の 60 ms 後が、基準より 1 往復以上遅れた（レビューの再現）。
//     基準の既定は、この main.js から先回りの待ちだけを外した写しなので、共通の部分（serveTerminal、探索）の遅れはこの確かめでは見えない。
//     main と比べるときは、環境変数 MOD_TEST_BASE に main の main.js を渡す（main の main.js には ahead が無く、渡さないと setup が投げる）。
//     間が 0 ms の回では、記録の行に最初の行の形の要約（first）が入ることも見る。
const SHAPES = [
  ["labels", { firstLine: "labels" }],
  ["nolabelsStale", { firstLine: "nolabels", stale: true }],
  ["unfiltered", { firstLine: "unfiltered" }],
  ["unfilteredNolabels", { firstLine: "unfiltered-nolabels" }],
  ["none", { firstLine: "none" }],
];

// 形と間ごとに別の確かめ（caseClaimShape-<形>-<間>）にする（並べて流すため。最初の行が無い形は、基準の 150 ms 後が約 2 秒かかる）。
async function claimShapeCase(name, opts, gap) {
  const o = { hcMs: SIZE_HC_MS, traceOn: true, ...opts };
  const rows = [];
  {
    const d = { main: [], base: [] };
    for (let i = 0; i < 2; i++) {
      for (const [k, file] of [
        ["main", "main.js"],
        ["base", "main_base.js"],
      ]) {
        const r = await claimAfterResult(o, gap, `${k}${gap}n${i}`, file);
        d[k].push(r?.claim && r.r1 != null ? r.d : Infinity);
        if (k === "main" && i === 0 && gap === 0) {
          // 記録の書き出しを待つ。
          await settle();
          const wakes = H.traceLines.map((s) => JSON.parse(s)).filter((l) => l.kind === "wake" && l.name !== "served" && l.result?.ahead);
          // 要約は、決まった名前の数（n、labels、pending、len）と、決まった語の error だけから成る（番地、ラベルの値、パスを含まない）。
          const summaryOk = (f) =>
            f &&
            typeof f === "object" &&
            Object.entries(f).every(([key, v]) => (["n", "labels", "pending", "len"].includes(key) && Number.isInteger(v)) || (key === "error" && ["none", "no-terminals", "parse"].includes(v)));
          check(
            `shape ${name}: 先回りの待ちの記録に、最初の行の形の要約（数と決まった語だけ）がある`,
            wakes.length > 0 && wakes.every((l) => summaryOk(l.result.first)),
            JSON.stringify(wakes.map((l) => l.result)),
          );
        }
      }
    }
    rows.push([gap, Math.min(...d.main), Math.min(...d.base)]);
  }
  console.log(`info shape ${name} ${gap}: [間, この版, 基準] ${JSON.stringify(rows)} ms`);
  check(`shape ${name} ${gap} ms: 引き受けまでが基準より遅くならない`, rows.every(([, m, b]) => m <= b + 50 + ONE_WAY_MS), JSON.stringify(rows));
}

// 41. 依頼の無い引き受けの印だけが残った端末でも、先回りの待ちはその後の依頼を読み流さない（PR #484 の再レビューの必須 1）。
//     先回りの待ちは、依頼ごとに同じ番号の印が無いかで判定する。依頼の数と印の数で比べていた版では、印が 1 つ残る端末の依頼を
//     定期の探索が拾うまで待ち、引き受けまでが約 1.6〜1.8 秒になった。
//     (1) t1 にほかの mod の印だけを置き、結果の 0、30、150 ms 後の依頼が、探索を挟まずに 1 往復より前に引き受けられること
//     (2) 本体の取り下げ（依頼、結果、印を消す）が mod の引き受けより先に着いた後、mod が自分の印を消し、続けて頼む 6 回の依頼が、
//         どれも 1 往復より前に引き受けられること
async function caseClaimOnlyLeft() {
  const rtt = 2 * ONE_WAY_MS + SIZE_HC_MS;
  for (const gap of [0, 30, 150]) {
    const rs = [];
    for (let i = 0; i < 2; i++) rs.push(await claimAfterResult({ hcMs: SIZE_HC_MS, claimOnly: true }, gap, `co${gap}n${i}`));
    const best = Math.min(...rs.map((r) => r?.d ?? Infinity));
    check(
      `claim only ${gap} ms: 印だけが残る端末でも、探索を挟まずに 1 往復より前に引き受ける`,
      rs.every((r) => r?.claim && r.scans.length === 0) && best < rtt,
      `${best} ms ${JSON.stringify(rs.map((r) => r?.scans.map(callName)))}`,
    );
  }

  reset({ hcMs: SIZE_HC_MS, shWake: true });
  await start();
  ask("t1", "wa", { op: "hello" });
  await sleep(70);
  setLabels("t1", [`${REQ}wa=`, `${RES}wa=`, `${CLAIM}wa=`, `${PENDING}=`]);
  await sleep(400);
  await settle();
  check("withdraw: 取り下げの後に、自分の引き受けの印を残さない", labelsOf("t1")[CLAIM + "wa"] === undefined, JSON.stringify(labelsOf("t1")));
  const ds = [];
  for (let i = 0; i < 6; i++) {
    const t0 = ask("t1", `wb${i}`, { op: "hello" });
    await waitReply("t1", `wb${i}`, 4000);
    const c = claimsOf(`wb${i}`)[0];
    ds.push(c ? c.start - t0 : Infinity);
  }
  console.log(`info withdraw: 取り下げの後に続けて頼む 6 回の引き受けまで ${JSON.stringify(ds)} ms（1 往復は ${rtt} ms）`);
  check("withdraw: 取り下げの後に続けて頼む依頼を、どれも 1 往復より前に引き受ける", ds.every((d) => d < rtt), JSON.stringify(ds));
}

// 40. 結果を書いた後の待ちで今の様子を見ても、処理できない依頼の印（ほかの mod が引き受けた依頼）が残る端末で、待ちをすぐ戻り続けない（#476）。
//     t2 にほかの mod の依頼を置いたまま、t1 の依頼を 1 つ処理し、その後の 1.5 秒の知らせの待ちの数を見る。
async function caseSnapshotStaleNoLoop() {
  reset({ hcMs: SIZE_HC_MS });
  await start();
  setLabels("t2", [`${REQ}o1=${JSON.stringify({ id: "o1", op: "hello" })}`, `${CLAIM}o1=other`, `${PENDING}=1`]);
  await settle();
  ask("t1", "s1", { op: "hello" });
  const r = await waitReply("t1", "s1", 3000);
  check("stale: 結果が返る", r !== null, "3 秒待っても結果が無い");
  const from = now();
  await sleep(1500);
  const waits = H.calls.filter((c) => c.on === "m1" && c.args[0] === "events" && c.t >= from);
  check("stale: 処理できない依頼の印が残っても、待ちをすぐ戻り続けない", waits.length <= 2, `1.5 秒に ${waits.length} 回`);
  check("stale: ほかの mod の依頼に手を出さない", labelsOf("t2")[RES + "o1"] === undefined, JSON.stringify(labelsOf("t2")));
}

// 窓を開いたタブを移る確かめ（#498）の道具。
//
// waitFor は、pred が真になるまで limit ms まで待ち、真になったかを返す（固定の長さを待たない。負荷で遅れても落ちない）。
async function waitFor(pred, limit = 3000) {
  const deadline = Date.now() + limit;
  while (Date.now() < deadline) {
    if (pred()) return true;
    await sleep(5);
  }
  return pred();
}

// TAB1 と TAB2 は、元のタブ（t1 の p1）と別のタブ（t3 の p3）にいるときの focused() である。
const TAB1 = { pane: "p1", terminal: "m1/t1", tab: "tab1" };
const TAB2 = { pane: "p3", terminal: "m1/t3", tab: "tab2" };

// opensOf と closesOf は、時刻 from より後の openOverlay と closeOverlay の呼び出しである。killsOf は、端末 term の hc kill である。
const opensOf = (from = 0) => H.calls.filter((c) => c.on === "overlay" && c.args[0] === "openOverlay" && c.t >= from);
const closesOf = (from = 0) => H.calls.filter((c) => c.on === "overlay" && c.args[0] === "closeOverlay" && c.t >= from);
const killsOf = (term) => H.calls.filter((c) => c.on === "m1" && c.args[0] === "kill" && c.args[1] === term);

// openOn は、端末 from から窓の端末 term を popup_show で出し、結果と openOverlay の spec を返す（窓は閉じない）。
async function openOn(from, id, term) {
  ask(from, id, { op: "popup_show", terminal: `m1/${term}`, width: 90, height: 80 });
  const t = await waitReply(from, id, 3000);
  const open = opensOf().findLast((c) => overlayTerminal(c) === `m1/${term}`);
  return { ok: t !== null, body: H.bodies.get(id), spec: open?.args[1], overlay: open?.args[2] };
}

// moveTo は、focused() を f にして（タブを移る）、窓の数が want になるまで待ち、なったかを返す。
async function moveTo(f, want, limit = 3000) {
  H.focused = f;
  return waitFor(() => H.overlays.size === want, limit);
}

// sameSpec は、出し直した窓の spec a が、最初の窓の spec b と、帯の props の gen のほかは同じかを返す。
function sameSpec(a, b) {
  const strip = (s) => JSON.stringify({ ...s, layout: { ...s.layout, children: s.layout.children.map((c) => ({ ...c, content: { ...c.content, props: c.content.props ? { ...c.content.props, gen: 0 } : undefined } })) } });
  return !!a && !!b && strip(a) === strip(b);
}

// tabScene は、端末の領域の中央に置く窓（at を渡す）を開ける状態の偽の herdr を作り、2 回開いて閉じ（1 桁と 1 行を覚え、at を決める）、
// t1 から窓の端末 t9 を開いたまま返す。panes は元のタブのペインの並びである（既定は t1 だけ）。
async function tabScene(opts = {}, panes = [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }]) {
  const geo = appGeo({});
  reset({ cellPx: CELL, sizes: { t1: { cols: 238, rows: 68 } }, hcMs: SIZE_HC_MS, layout: () => appLayout({}), traceOn: true, ...opts });
  H.panes = panes;
  H.focused = { ...TAB1 };
  const m = await start();
  bandSize(m, geo.bandW, 22);
  for (let i = 0; i < 2; i++) await showFrom("t1", `w${i}`, "t9");
  return openOn("t1", "s1", "t9");
}

// popupLog は、mod の記録の kind が popup の行の name の列である。
const popupLog = () => H.traceLines.map((s) => JSON.parse(s)).filter((l) => l.kind === "popup");

// 42. 窓を開いたタブから別のタブへ移ると、窓を閉じ、端末は残す（hc kill を打たない。窓の上の帯の close で終わらせない）。元のタブへ戻ると、
//     同じ端末を、同じ大きさと位置の窓に出し直す（#498）。移ってから窓が閉じるまでと、戻ってから窓が出るまでは、hc を打たない。
//     出し直した後のフォーカス: 隠す前にポップアップ（元の端末か窓の端末）にあり、戻った後に元のタブの別のペインにあれば、元の端末へ戻す。
//     元の端末にあれば何もしない。直す前の main.js は、別のタブへ移っても窓を閉じない。
async function caseTabHide() {
  const first = await tabScene({}, [
    { pane: "p1", terminal: "m1/t1", tab: "tab1" },
    { pane: "p2", terminal: "m1/t2", tab: "tab1" },
    { pane: "p3", terminal: "m1/t3", tab: "tab2" },
  ]);
  check("tab: 窓が開く", first.ok && !first.body?.error && first.spec?.at, JSON.stringify(first.body));
  if (!first.ok || !first.spec) return;
  // 利用者が窓を押した（窓の端末にキーボードがある）。
  H.focused = { pane: null, terminal: "m1/t9", tab: "tab1" };
  await sleep(150);
  const t0 = now();
  const hidden = await moveTo(TAB2, 0);
  check("tab: 別のタブへ移ると窓が閉じる", hidden, `窓 ${H.overlays.size} 個`);
  if (!hidden) return;
  const tHide = closesOf(t0)[0]?.t ?? now();
  check("tab: 窓を閉じるまでに hc を打たない", hcCalls(t0, tHide, (a) => a[0] !== "events" && a[0] !== "ls").length === 0, JSON.stringify(hcCalls(t0, tHide, () => true)));
  console.log(`info tab: 移ってから窓を閉じるまで ${tHide - t0} ms`);
  // 帯の close（閉じた窓の写し）が呼ばれた後も、端末を終わらせない。
  await waitFor(() => H.bandCloses > 0, 1000);
  await sleep(300);
  check("tab: 帯の close が呼ばれる", H.bandCloses > 0, `${H.bandCloses} 回`);
  check("tab: 隠している間は端末を hc kill しない", killsOf("t9").length === 0, JSON.stringify(killsOf("t9")));
  // 隠している間の依頼は、元の端末からでも busy にならない（別のタブからは窓を開ける）ことは caseTabTwoPopups で見る。
  const t1 = now();
  const back = await moveTo({ pane: "p2", terminal: "m1/t2", tab: "tab1" }, 1);
  check("tab: 元のタブへ戻ると窓を出し直す", back, `窓 ${H.overlays.size} 個`);
  if (!back) return;
  const re = opensOf(t1)[0];
  check("tab: 出し直す窓は同じ端末", re && overlayTerminal(re) === "m1/t9", JSON.stringify(re?.args[1]));
  check("tab: 出し直す窓は同じ大きさと位置", sameSpec(re?.args[1], first.spec), `${JSON.stringify(re?.args[1])} / ${JSON.stringify(first.spec)}`);
  check("tab: 出し直す窓の帯は新しい番号", re?.args[1]?.layout?.children?.[0]?.content?.props?.gen !== first.spec.layout.children[0].content.props.gen, JSON.stringify(re?.args[1]?.layout?.children?.[0]));
  check("tab: 窓を出し直すまでに hc を打たない", hcCalls(t1, re.t, (a) => a[0] !== "events" && a[0] !== "ls").length === 0, JSON.stringify(hcCalls(t1, re.t, () => true)));
  console.log(`info tab: 戻ってから窓を出すまで ${re.t - t1} ms`);
  const focus = await waitFor(() => H.calls.some((c) => c.on === "run" && c.t >= t1 && c.args[0] === "pane.focus"), 1000);
  const fc = H.calls.find((c) => c.on === "run" && c.t >= t1 && c.args[0] === "pane.focus");
  check("tab: 戻った先が元のタブの別のペインなら、元の端末へフォーカスを戻す", focus && fc.args[1]?.terminal === "m1/t1", JSON.stringify(fc));
  // 2 回目: 元の端末にいるまま移って戻る。戻った先が元の端末なら、フォーカスを動かさない。
  H.focused = { ...TAB1 };
  await sleep(150);
  await moveTo(TAB2, 0);
  const t2 = now();
  const back2 = await moveTo({ ...TAB1 }, 1);
  await sleep(200);
  check("tab: 2 回目も出し直す", back2 && opensOf(t2).length === 1, `窓 ${H.overlays.size} 個、開いた ${opensOf(t2).length} 回`);
  check("tab: 元の端末へ戻ったらフォーカスを動かさない", !H.calls.some((c) => c.on === "run" && c.t >= t2 && c.args[0] === "pane.focus"), "pane.focus を呼んだ");
  check("tab: 移って戻っても端末を hc kill しない", killsOf("t9").length === 0, JSON.stringify(killsOf("t9")));
  // 記録に、隠した・出し直したが残る。
  await waitFor(() => popupLog().filter((l) => l.name === "reshow").length >= 2, 2000);
  const names = popupLog().map((l) => l.name);
  check("tab: 記録に hide と reshow が残る", names.filter((n) => n === "hide").length === 2 && names.filter((n) => n === "reshow").length === 2, JSON.stringify(names));
  const hide = popupLog().find((l) => l.name === "hide");
  check("tab: hide の行にタブと、隠す前のフォーカスが入る", hide?.result?.tab === "tab1" && hide?.result?.now === "tab2" && hide?.result?.focus === "popup", JSON.stringify(hide?.result));
  // 中のコマンドが終われば、今までどおり窓を閉じ、次のポップアップが開く。
  check("tab: 端末が終われば窓を閉じる", await endWindow("t9"), `窓 ${H.overlays.size} 個`);
  const next = await openOn("t1", "s2", "t8");
  check("tab: 次のポップアップが開く", next.ok && !next.body?.error && H.overlays.size === 1, JSON.stringify(next.body));
}

// 43. 隠している間に、本体がポップアップを閉じる（popup_close）、端末が終わる、出し直しが投げる、元のタブが閉じられる、のどれでも、
//     出し直さず、端末を残さず、次のポップアップが普通に開く（#498）。
async function caseTabHiddenEnds() {
  for (const how of ["popup_close", "terminal", "reshow-throws", "tab-gone"]) {
    const first = await tabScene();
    if (!first.ok) {
      check(`hidden ${how}: 窓が開く`, false, JSON.stringify(first.body));
      continue;
    }
    if (!(await moveTo(TAB2, 0))) {
      check(`hidden ${how}: 別のタブへ移ると窓が閉じる`, false, `窓 ${H.overlays.size} 個`);
      continue;
    }
    const t0 = now();
    if (how === "popup_close") {
      ask("t1", "c1", { op: "popup_close" });
      const r = await waitReply("t1", "c1", 3000);
      console.log(`info hidden ${how}: popup_close の依頼から結果まで ${r === null ? null : r - t0} ms`);
      check(`hidden ${how}: popup_close の結果が返る`, r !== null && !H.bodies.get("c1")?.error, JSON.stringify(H.bodies.get("c1")));
      check(`hidden ${how}: 端末を hc kill する`, await waitFor(() => killsOf("t9").length === 1, 2000), JSON.stringify(killsOf("t9")));
    } else if (how === "terminal") {
      setLabels("t9", ["vi-imitation.popup="]);
      // 窓の端末の見張り（watchPopups の hc ls）が、隠している席も見て気づくまで待つ。隠している席だけの間の探索は IDLE_POLL_MS（2 秒）ごと。
      const seen = await waitFor(() => popupLog().some((l) => l.name === "hidden_gone"), 6000);
      check(`hidden ${how}: 端末の終わりに気づく`, seen, JSON.stringify(popupLog().map((l) => l.name)));
      console.log(`info hidden ${how}: 端末の終わりから気づくまで ${now() - t0} ms`);
    } else if (how === "tab-gone") {
      H.spaces = () => [{ tabs: [{ id: "tab2" }] }];
      check(`hidden ${how}: 端末を hc kill する`, await waitFor(() => killsOf("t9").length === 1, 2000), JSON.stringify(killsOf("t9")));
    } else {
      H.openFail = true;
    }
    // 元のタブへ戻る。
    H.focused = { ...TAB1 };
    if (how === "reshow-throws") {
      check(`hidden ${how}: 出し直しが投げたら端末を hc kill する`, await waitFor(() => killsOf("t9").length === 1, 2000), JSON.stringify(killsOf("t9")));
      H.openFail = false;
    }
    await sleep(300);
    check(`hidden ${how}: 出し直さない`, opensOf(t0).length === 0 && H.overlays.size === 0, JSON.stringify(opensOf(t0)));
    if (how === "reshow-throws" || how === "tab-gone") {
      await waitFor(() => popupLog().some((l) => l.name === "hidden_end"), 2000);
      const end = popupLog().find((l) => l.name === "hidden_end");
      const want = how === "tab-gone" ? "tab-gone" : "reshow failed: fake openOverlay failed";
      check(`hidden ${how}: 記録に理由が残る`, end?.result?.why === want, JSON.stringify(end?.result));
    }
    check(`hidden ${how}: 端末の hc kill は多くて 1 回`, killsOf("t9").length <= 1, JSON.stringify(killsOf("t9")));
    await settle();
    const next = await openOn("t1", "n1", "t8");
    check(`hidden ${how}: 次のポップアップが開く`, next.ok && !next.body?.error && next.body?.terminal === "t8" && H.overlays.size === 1, JSON.stringify(next.body));
  }
}

// 44. 行って戻るを続けて繰り返しても、窓は多くて 1 つで、同じ端末を出し、端末を終わらせない。刻み（50 ms）より短い間隔で移っても、
//     窓を出し直している途中に移っても、最後にいるタブで窓の有無が決まる（#498）。
async function caseTabRepeat() {
  const first = await tabScene();
  if (!first.ok) {
    check("repeat: 窓が開く", false, JSON.stringify(first.body));
    return;
  }
  let max = 0;
  let watching = true;
  (async () => {
    while (watching) {
      max = Math.max(max, H.overlays.size);
      await sleep(1);
    }
  })();
  for (const gap of [150, 80, 20, 5]) {
    for (let i = 0; i < 4; i++) {
      H.focused = { ...TAB2 };
      await sleep(gap);
      H.focused = { ...TAB1 };
      await sleep(gap);
    }
  }
  const back = await waitFor(() => H.overlays.size === 1, 2000);
  await sleep(200);
  check("repeat: 最後に元のタブにいれば窓は 1 つ", back && H.overlays.size === 1, `窓 ${H.overlays.size} 個`);
  // 出し直しに時間がかかる（openOverlay が 200 ms）間に別のタブへ移ると、出し直した窓を次の刻みで閉じる。
  H.openMs = 200;
  await moveTo(TAB2, 0);
  // 戻って、出し直しが始まる（刻みの 50 ms のうち）のを待ってから、openOverlay が戻る前にまた移る。
  const started = H.openStarted;
  H.focused = { ...TAB1 };
  const mid = await waitFor(() => H.openStarted > started, 2000);
  H.focused = { ...TAB2 };
  check("repeat: 出し直しの途中に移る", mid && H.overlays.size === 0, `始まった ${mid}、窓 ${H.overlays.size} 個`);
  const gone = await waitFor(() => H.overlays.size === 0, 2000);
  await sleep(400);
  check("repeat: 出し直す途中に移ると、窓を残さない", gone && H.overlays.size === 0, `窓 ${H.overlays.size} 個`);
  H.openMs = 0;
  const back2 = await moveTo({ ...TAB1 }, 1);
  watching = false;
  check("repeat: また戻れば窓を出す", back2, `窓 ${H.overlays.size} 個`);
  check("repeat: 窓は一度に多くて 1 つ", max <= 1, `${max} 個`);
  const terms = new Set(opensOf().map(overlayTerminal));
  check("repeat: どの窓も同じ端末", terms.size === 1, JSON.stringify([...terms]));
  check("repeat: 端末を hc kill しない", killsOf("t9").length === 0, JSON.stringify(killsOf("t9")));
}

// 45. 2 つに割ったタブから開いた窓も、移って戻ると同じ大きさと位置で出し直す（#498）。
async function caseTabSplit() {
  const panes = [
    { pane: "p1", terminal: "m1/t1", tab: "tab1" },
    { pane: "p2", terminal: "m1/t2", tab: "tab1" },
  ];
  const first = await tabScene({ sizes: { t1: { cols: 238, rows: 68 }, t2: { cols: 116, rows: 68 } } }, [{ pane: "p1", terminal: "m1/t1", tab: "tab1" }]);
  if (!first.ok) {
    check("split: 窓が開く", false, JSON.stringify(first.body));
    return;
  }
  await endWindow("t9");
  // 左右に割ったタブの t2 から開く。
  H.panes = panes;
  H.focused = { pane: "p2", terminal: "m1/t2", tab: "tab1" };
  ask("t2", "h2", { op: "hello" });
  await waitReply("t2", "h2", 3000);
  await settle();
  const r = await openOn("t2", "s2", "t9");
  check("split: 割ったタブから窓が開く", r.ok && !r.body?.error && r.spec, JSON.stringify(r.body));
  if (!r.spec) return;
  const hidden = await moveTo(TAB2, 0);
  const t1 = now();
  const back = await moveTo({ pane: "p2", terminal: "m1/t2", tab: "tab1" }, 1);
  const re = opensOf(t1)[0];
  check("split: 移ると隠し、戻ると出し直す", hidden && back, `窓 ${H.overlays.size} 個`);
  check("split: 同じ端末を同じ大きさと位置で出し直す", re && overlayTerminal(re) === "m1/t9" && sameSpec(re.args[1], r.spec), `${JSON.stringify(re?.args[1])} / ${JSON.stringify(r.spec)}`);
  check("split: 端末を hc kill しない", killsOf("t9").length === 0, JSON.stringify(killsOf("t9")));
}

// 46. 別のタブにポップアップが 2 つあるとき（tab1 の窓を隠している間に、tab2 から開く）、隠している窓は busy に数えず、いるタブの窓だけを
//     出す。片方の端末が終われば、その窓だけを閉じる（#498）。
async function caseTabTwoPopups() {
  const first = await tabScene({ sizes: { t1: { cols: 238, rows: 68 }, t3: { cols: 238, rows: 68 } } }, [
    { pane: "p1", terminal: "m1/t1", tab: "tab1" },
    { pane: "p3", terminal: "m1/t3", tab: "tab2" },
  ]);
  if (!first.ok) {
    check("two: 窓が開く", false, JSON.stringify(first.body));
    return;
  }
  await moveTo(TAB2, 0);
  const second = await openOn("t3", "s3", "t8");
  check("two: 隠している窓があっても、別のタブから窓が開く", second.ok && !second.body?.busy && !second.body?.error && H.overlays.size === 1, JSON.stringify(second.body));
  const shown = () => [...H.overlays].map((id) => overlayTerminal(H.calls.find((c) => c.args[0] === "openOverlay" && c.args[2] === id)));
  // 見えている窓が開いている間の次の依頼は、今までどおり busy。
  ask("t3", "s4", { op: "popup_show", terminal: "m1/t7" });
  await waitReply("t3", "s4", 3000);
  check("two: 見えている窓があれば busy", H.bodies.get("s4")?.busy === true, JSON.stringify(H.bodies.get("s4")));
  await moveTo({ ...TAB1 }, 1);
  await sleep(150);
  check("two: tab1 では tab1 の窓だけ", H.overlays.size === 1 && shown()[0] === "m1/t9", JSON.stringify(shown()));
  await moveTo({ ...TAB2 }, 1);
  await sleep(150);
  check("two: tab2 では tab2 の窓だけ", H.overlays.size === 1 && shown()[0] === "m1/t8", JSON.stringify(shown()));
  // tab2 の窓の端末が終わる。
  setLabels("t8", ["vi-imitation.popup="]);
  check("two: 終わった端末の窓を閉じる", await waitFor(() => H.overlays.size === 0, 3000), JSON.stringify(shown()));
  const back = await moveTo({ ...TAB1 }, 1);
  await sleep(150);
  check("two: tab1 へ戻ると tab1 の窓を出す", back && H.overlays.size === 1 && shown()[0] === "m1/t9", JSON.stringify(shown()));
  check("two: どちらの端末も hc kill しない", killsOf("t9").length === 0 && killsOf("t8").length === 0, JSON.stringify([...killsOf("t9"), ...killsOf("t8")]));
}

// 47. 窓の属するタブは、依頼を書いた元の端末のタブにする（PR #499 のレビューの必須 1）。元の端末で頼んだ後、mod が処理する前に別のタブへ
//     移っていても、元のタブへ戻ったら窓が見え、移った先のタブでは隠れる。元の端末のタブを引けない（focused() が元の端末でなく、panes() に
//     tab が無い）ときは、窓を隠さず出したままにし、記録に no_tab を残す。
async function caseTabFromTab() {
  const first = await tabScene();
  if (!first.ok) {
    check("from: 窓が開く", false, JSON.stringify(first.body));
    return;
  }
  await endWindow("t9");
  // 利用者は t1（tab1）で頼んですぐ tab2 へ移り、mod は tab2 にいる間に処理する。
  H.focused = { ...TAB2 };
  const r = await openOn("t1", "f1", "t8");
  check("from: 結果は窓の端末", r.ok && !r.body?.error && r.body?.terminal === "t8", JSON.stringify(r.body));
  check("from: 移った先のタブでは窓を隠す", await waitFor(() => H.overlays.size === 0, 2000), `窓 ${H.overlays.size} 個`);
  check("from: 端末は残す", killsOf("t8").length === 0, JSON.stringify(killsOf("t8")));
  const back = await moveTo({ ...TAB1 }, 1);
  await sleep(200);
  check("from: 元のタブへ戻ると窓が見える", back && H.overlays.size === 1, `窓 ${H.overlays.size} 個、記録 ${JSON.stringify(popupLog().map((l) => [l.name, l.result?.tab, l.result?.now]))}`);
  const hide = popupLog().find((l) => l.name === "hide");
  check("from: 隠した行の窓のタブは元の端末のタブ", hide?.result?.tab === "tab1" && hide?.result?.now === "tab2", JSON.stringify(hide?.result));
  await endWindow("t8");

  // 元の端末のタブを引けない。
  H.panes = [{ pane: "p1", terminal: "m1/t1" }];
  H.focused = { ...TAB2 };
  const r2 = await openOn("t1", "f2", "t7");
  check("from 引けない: 窓が出る", r2.ok && !r2.body?.error && H.overlays.size === 1, JSON.stringify(r2.body));
  await moveTo({ ...TAB1 }, 1);
  await sleep(200);
  H.focused = { ...TAB2 };
  await sleep(200);
  check("from 引けない: タブを移っても窓を隠さない", H.overlays.size === 1 && !popupLog().some((l) => l.name === "hide" && l.id === "f2"), `窓 ${H.overlays.size} 個`);
  await waitFor(() => popupLog().some((l) => l.name === "no_tab"), 3000);
  check("from 引けない: 記録に no_tab が残る", popupLog().some((l) => l.name === "no_tab"), JSON.stringify(popupLog().map((l) => l.name)));
}

// 48. 出し直した後に、隠す前の窓の帯の close が遅れて届いても、端末を終わらせない（窓の番号 gen で見分ける。PR #499 のレビューの推奨 2）。
//     出し直した窓の帯の close（利用者が閉じた、レイアウトを替えた）なら、今までどおり端末を終わらせる。
async function caseTabStaleBandClose() {
  const first = await tabScene();
  if (!first.ok || first.overlay == null) {
    check("stale band: 窓が開く", false, JSON.stringify(first.body));
    return;
  }
  const oldBand = H.allBands.get(first.overlay);
  check("stale band: 窓の帯の写しがある", !!oldBand, `窓 ${first.overlay}`);
  if (!oldBand) return;
  await moveTo(TAB2, 0);
  const t1 = now();
  await moveTo({ ...TAB1 }, 1);
  const re = opensOf(t1)[0];
  await sleep(100);
  await oldBand.close({});
  await sleep(300);
  check("stale band: 古い帯の close では端末を終わらせない", killsOf("t9").length === 0 && H.overlays.size === 1, `kill ${killsOf("t9").length} 回、窓 ${H.overlays.size} 個`);
  const newBand = re ? H.allBands.get(re.args[2]) : null;
  check("stale band: 出し直した窓の帯の写しがある", !!newBand, JSON.stringify(re?.args[2]));
  if (!newBand) return;
  await newBand.close({});
  check("stale band: 出し直した窓の帯の close では端末を終わらせる", await waitFor(() => killsOf("t9").length === 1, 2000), `kill ${killsOf("t9").length} 回`);
}

// 49. 隠している窓だけの間は、窓が無いときと同じ間隔で探す（hc を打ち続けない。PR #499 のレビューの推奨 3）。3 秒の間の hc の数を、
//     窓が無いときと比べる。
async function caseTabHiddenIdle() {
  const first = await tabScene();
  if (!first.ok) {
    check("idle: 窓が開く", false, JSON.stringify(first.body));
    return;
  }
  await moveTo(TAB2, 0);
  await sleep(600);
  const a = now();
  await sleep(3000);
  const hidden = hcCalls(a, now(), (x) => x[0] !== "events").length;
  H.focused = { ...TAB1 };
  await endWindow("t9");
  await sleep(600);
  const b = now();
  await sleep(3000);
  const none = hcCalls(b, now(), (x) => x[0] !== "events").length;
  console.log(`info idle: 3 秒の hc は、隠している間 ${hidden} 回、窓が無いとき ${none} 回`);
  check("idle: 隠している間の hc は、窓が無いときの 2 倍と 2 回まで", hidden <= none * 2 + 2, `隠している間 ${hidden} 回、窓が無いとき ${none} 回`);
}

// 50. 窓が出てから見張り始める（ready）までにタブを移っても、戻った先が元のタブの別のペインなら元の端末へフォーカスを戻す
//     （PR #499 のレビューの推奨 4）。窓の端末のラベルに 600 ms かけ、その間に窓を押してから移る。
async function caseTabBeforeReady() {
  const first = await tabScene({}, [
    { pane: "p1", terminal: "m1/t1", tab: "tab1" },
    { pane: "p2", terminal: "m1/t2", tab: "tab1" },
    { pane: "p3", terminal: "m1/t3", tab: "tab2" },
  ]);
  if (!first.ok) {
    check("ready: 窓が開く", false, JSON.stringify(first.body));
    return;
  }
  await endWindow("t9");
  H.labelMs = { t8: 600 };
  const started = H.openStarted;
  ask("t1", "r1", { op: "popup_show", terminal: "m1/t8", width: 90, height: 80 });
  await waitFor(() => H.openStarted > started, 3000);
  H.focused = { pane: null, terminal: "m1/t8", tab: "tab1" };
  await sleep(100);
  H.focused = { ...TAB2 };
  const r = await waitReply("t1", "r1", 3000);
  check("ready: 結果が返る", r !== null && !H.bodies.get("r1")?.error, JSON.stringify(H.bodies.get("r1")));
  check("ready: 見張り始めた後に隠す", await waitFor(() => H.overlays.size === 0, 2000), `窓 ${H.overlays.size} 個`);
  const t1 = now();
  await moveTo({ pane: "p2", terminal: "m1/t2", tab: "tab1" }, 1);
  const focus = await waitFor(() => H.calls.some((c) => c.on === "run" && c.t >= t1 && c.args[0] === "pane.focus"), 1000);
  const fc = H.calls.find((c) => c.on === "run" && c.t >= t1 && c.args[0] === "pane.focus");
  check("ready: 戻ると元の端末へフォーカスを戻す", focus && fc.args[1]?.terminal === "m1/t1", JSON.stringify(fc));
}

// splitScene は、ペインの大きさを px で持つ偽の herdr app の pane.split、pane.swap、pane.resize を、runImpl に入れる（#570）。
// 端末の桁と行（sizes）は、ペインの px を 1 桁 cw と 1 行 ch で割った値（切り捨て）にする。lag ms があれば、ペインの大きさが変わってから
// 端末の桁と行が変わるまで lag だけ遅らせる（端末が herdr app のペインに追いつくまでの遅れを真似る）。
//   pane.split {direction, pane}: 元のペインの px を半分（新しいペインが切り捨ての側）に分け、新しいペイン p<n> と端末 m1/t<n>（n は 9 から）を
//     panes() に足して { pane, terminal } を返す。新しい端末の桁と行は、lag の間は元の端末と同じ（ペインに合わせる前）
//   pane.swap {pane, target}: 2 つのペインの並びを入れ替える（大きさは場所に付いたまま）
//   pane.resize {direction, pane, px}: pane の direction の側の境目を direction へ px 動かす（mod の読みと同じ。fitSplit）。
//     pane のその側に、割ったペインの間の境目が無ければ誤り { error } を返す。wrongWay なら逆へ動かす。resizeError なら必ず誤りを返す
// born があれば、新しい端末は割った後の born.ms の間、ペインに合わせる前の桁と行 { cols, rows } を返す（ms が Infinity なら合わせない。
// PR #574 のレビューの必須 1。待たせた端末の 200 × 120 や、80 × 24 で始まる端末を真似る）。first は、最初の新しいペインの番号である。
function splitScene({ cw = 9, ch = 18, lag = 0, wrongWay = false, resizeError = false, born = null, first = 9 } = {}) {
  const gen = H;
  let next = first;
  // groups は、割ったペインの組 { axis, a, b, pxA, pxB }（a が左か上）である。
  const groups = [];
  const termOf = (p) => gen.panes.find((x) => x.id === p)?.terminal?.replace(/^m1\//, "");
  const apply = (g) => {
    const set = () => {
      if (!gen.alive) return;
      for (const [p, px] of [
        [g.a, g.pxA],
        [g.b, g.pxB],
      ]) {
        const t = termOf(p);
        const s = { ...gen.sizes.get(t) };
        if (g.axis === "w") s.cols = Math.floor(px / cw);
        else s.rows = Math.floor(px / ch);
        gen.sizes.set(t, s);
      }
    };
    if (lag > 0) setTimeout(set, lag);
    else set();
  };
  gen.runImpl = {
    "pane.split": (args) => {
      const n = next++;
      const pane = `p${n}`;
      const term = `t${n}`;
      gen.panes.push({ id: pane, terminal: `m1/${term}` });
      const src = gen.sizes.get(termOf(args.pane));
      if (!src) return { pane, terminal: `m1/${term}` };
      gen.sizes.set(term, { ...src });
      const axis = args.direction === "down" ? "h" : "w";
      const total = axis === "w" ? src.cols * cw : src.rows * ch;
      const g = { axis, a: args.pane, b: pane, pxB: Math.floor(total / 2) };
      g.pxA = total - g.pxB;
      groups.push(g);
      if (born) {
        gen.sizes.set(term, { cols: born.cols, rows: born.rows });
        if (Number.isFinite(born.ms)) setTimeout(() => gen.alive && apply(g), born.ms);
      } else {
        apply(g);
      }
      return { pane, terminal: `m1/${term}` };
    },
    "pane.swap": (args) => {
      const g = groups.findLast((x) => [x.a, x.b].includes(args.pane) && [x.a, x.b].includes(args.target));
      if (!g) return { error: "fake swap: no such panes" };
      [g.a, g.b, g.pxA, g.pxB] = [g.b, g.a, g.pxB, g.pxA];
      apply(g);
      return {};
    },
    "pane.resize": (args) => {
      if (resizeError) return { error: "fake resize failed" };
      const g = groups.findLast((x) => x.a === args.pane || x.b === args.pane);
      if (!g) return { error: "fake resize: no such pane" };
      const horizontal = args.direction === "left" || args.direction === "right";
      if (horizontal !== (g.axis === "w")) return { error: "fake resize: no border on that axis" };
      const side = g.a === args.pane ? (horizontal ? "right" : "down") : horizontal ? "left" : "up";
      if (args.direction !== side) return { error: `fake resize: no border on the ${args.direction} of ${args.pane}` };
      let d = args.direction === "right" || args.direction === "down" ? args.px : -args.px;
      if (wrongWay) d = -d;
      const min = g.axis === "w" ? cw : ch;
      g.pxA = Math.max(min, g.pxA + d);
      g.pxB = Math.max(min, g.pxB - d);
      apply(g);
      return {};
    },
  };
}

// splitAsk は、端末 term から split を頼み（argv と focus は決まった値、ほかは req）、{ t0 頼んだ時刻, t1 結果の時刻, body 結果 } を返す（#570）。
async function splitAsk(term, id, req, limit = 8000) {
  const t0 = ask(term, id, { op: "split", argv: ["x"], focus: false, ...req });
  const t1 = await waitReply(term, id, limit);
  return { t0, t1, body: H.bodies.get(id) ?? null };
}

// resizesSince は、時刻 from より後の pane.resize の引数の列を返す。
function resizesSince(from) {
  return H.calls.filter((c) => c.on === "run" && c.t >= from && c.args[0] === "pane.resize").map((c) => c.args[1]);
}

// SPLIT_SIZES は、割る前の元の端末の桁と行である（238 × 60。2026-11-30 のオーナーの記録の全画面の端末の桁と行）。
const SPLIT_SIZES = { t1: { cols: 238, rows: 60 }, t2: { cols: 238, rows: 60 } };

// 右に size 22 で割る（#570）。元の 238 桁の 22% は 52 桁、割った直後の新しいペインは 119 桁。1 桁は本当は 9 px で、mod は仮の 8 px から始める。
// 1 回目は元のペインの右の境目を (119 − 52) × 8 = 536 px 動かし（新しいペインは 59 桁）、動いた 60 桁から 1 桁を 536 / 60 ≒ 8.93 px と測って、
// 2 回目に 7 × 8.93 ≒ 63 px 動かして 52 桁にする。端末の桁は境目を動かしてから 100 ms 遅れて変わる。
// 次の split（t2 から）は、測った 1 桁で 1 回で 52 桁にする。フォーカスは合わせるのを待たずに先に戻す（PR #574 のレビューの推奨 1）。
// 元の端末の桁を、動かす前（119）と後（(1071 + 536 + 63) / 9 の切り捨ての 185）で記録に書く（推奨 2）。
async function caseSplitSizeRight() {
  reset({ sizes: SPLIT_SIZES });
  splitScene({ cw: 9, lag: 100 });
  await start();
  const r = await splitAsk("t1", "s1", { direction: "right", size: 22 });
  check("right: 結果が返り、誤りが無い", r.t1 !== null && r.body && !r.body.error && r.body.terminal === "t9", JSON.stringify(r.body));
  if (r.t1 === null) return;
  const d = r.body.diag;
  const rs = resizesSince(r.t0);
  check(
    "right: 材料（百分率、元の桁、狙い、割った後の桁、仮の 1 桁）",
    d && d.pct === 22 && d.axis === "c" && d.src === 238 && d.target === 52 && d.n1 === 119 && d.unit?.from === "default" && d.unit?.px === 8,
    JSON.stringify(d),
  );
  check("right: 1 回目は元のペインの右の境目を 536 px 動かす", rs[0]?.pane === "p1" && rs[0]?.direction === "right" && rs[0]?.px === 536, JSON.stringify(rs));
  check("right: 測った 1 桁", Math.abs((d?.learned ?? 0) - 8.93) < 0.01, JSON.stringify(d));
  check(
    "right: 2 回目で狙いの 52 桁になる",
    rs.length === 2 && rs[1]?.pane === "p1" && rs[1]?.px === 63 && d?.why === "done" && d?.steps?.[1]?.n === 52 && H.sizes.get("t9").cols === 52,
    `${JSON.stringify(rs)} ${JSON.stringify(d)}`,
  );
  const runs = H.calls.filter((c) => c.on === "run" && c.t >= r.t0).map((c) => c.args[0]);
  check("right: 割る、フォーカス、合わせるの順", runs.join(",") === "pane.split,pane.focus,pane.resize,pane.resize", JSON.stringify(runs));
  check("right: 元の端末の動かす前と後の桁", d?.f1 === 119 && d?.f2 === 185, JSON.stringify(d));
  const r2 = await splitAsk("t2", "s2", { direction: "right", size: 22 });
  const d2 = r2.body?.diag;
  const rs2 = resizesSince(r2.t0);
  check(
    "right: 次の split は測った 1 桁で 1 回で合う",
    r2.body?.terminal === "t10" && rs2.length === 1 && rs2[0]?.px === 599 && d2?.unit?.from === "split" && H.sizes.get("t10").cols === 52,
    `${JSON.stringify(rs2)} ${JSON.stringify(d2)}`,
  );
}

// 左に size 22 で割る（#570。右に割ってから入れ替え、新しいペインが左）。1 桁は 8 px（仮の値と同じ）。入れ替えの後に、
// 元のペイン（右）の左の境目を左へ 536 px 動かし、1 回で 52 桁にする。
async function caseSplitSizeLeft() {
  reset({ sizes: SPLIT_SIZES });
  splitScene({ cw: 8 });
  await start();
  const r = await splitAsk("t1", "s1", { direction: "left", size: 22 });
  check("left: 結果が返り、誤りが無い", r.t1 !== null && r.body && !r.body.error && r.body.terminal === "t9", JSON.stringify(r.body));
  if (r.t1 === null) return;
  const rs = resizesSince(r.t0);
  const d = r.body.diag;
  check(
    "left: 元のペインの左の境目を左へ 536 px 動かし、52 桁になる",
    rs.length === 1 && rs[0]?.pane === "p1" && rs[0]?.direction === "left" && rs[0]?.px === 536 && d?.why === "done" && H.sizes.get("t9").cols === 52,
    `${JSON.stringify(rs)} ${JSON.stringify(d)}`,
  );
  const runs = H.calls.filter((c) => c.on === "run" && c.t >= r.t0).map((c) => c.args[0]);
  check("left: 入れ替え、フォーカスを戻した後に合わせる", runs.join(",") === "pane.split,pane.swap,pane.focus,pane.resize", JSON.stringify(runs));
}

// keep のある split（#584。本体が、カーソルのあるペイン t2 と別の t1 のペインを割らせる）は、依頼を書いた端末 t1 のペインを割り、
// フォーカスは t1 のペインでなく keep の t2 のペインへ戻す。大きさは今までどおり t1 のペインに対して合わせる。
// keep の端末を出すペインが無ければ、t1 のペインへ戻して focus_error に書く（割ったペインは返す）。
async function caseSplitKeep() {
  reset({ sizes: SPLIT_SIZES });
  splitScene({ cw: 8 });
  await start();
  const r = await splitAsk("t1", "s1", { direction: "left", size: 22, keep: "t2" });
  check("keep: 結果が返り、誤りが無い", r.t1 !== null && r.body && !r.body.error && !r.body.focus_error && r.body.terminal === "t9", JSON.stringify(r.body));
  if (r.t1 === null) return;
  const runs = H.calls.filter((c) => c.on === "run" && c.t >= r.t0 && c.args[0] !== "pane.resize").map((c) => c.args);
  check(
    "keep: t1 のペインを割り、入れ替え、keep の t2 のペインへフォーカスを戻す",
    runs.length === 3 && runs[0][0] === "pane.split" && runs[0][1]?.pane === "p1" && runs[1][0] === "pane.swap" &&
      runs[2][0] === "pane.focus" && runs[2][1]?.pane === "p2",
    JSON.stringify(runs),
  );
  check("keep: 大きさは t1 のペインに対して合わせる", r.body.diag?.src === 238 && H.sizes.get("t9").cols === 52, JSON.stringify(r.body.diag));
  const g = await splitAsk("t1", "s2", { direction: "right", keep: "t77" });
  const focus = H.calls.filter((c) => c.on === "run" && c.t >= g.t0 && c.args[0] === "pane.focus").map((c) => c.args[1]);
  check(
    "keep gone: 無い端末へ pane.focus を呼ばずに元のペインへ戻し、focus_error に書く",
    g.body?.terminal === "t10" && !g.body.error && /t77/.test(g.body.focus_error ?? "") && focus.length === 1 && focus[0]?.pane === "p1",
    `${JSON.stringify(g.body)} ${JSON.stringify(focus)}`,
  );
  const f = await splitAsk("t1", "s3", { direction: "right", keep: "t2", focus: true });
  const focus3 = H.calls.filter((c) => c.on === "run" && c.t >= f.t0 && c.args[0] === "pane.focus").map((c) => c.args[1]);
  check("keep focus: focus なら keep に依らず新しいペインへ移す", focus3.length === 1 && focus3[0]?.pane === "p11", JSON.stringify(focus3));
}

// フォーカスの無い端末からの split（#589）。本物と同じく panes() に id が無く、mod は pane.focus {terminal} と focused() でペインを引く。
// focused() は pane.focus の 70 ms 後に変わる（2026-12-09 のオーナーの記録で、直後はまだ前の端末で、67 ms 後の記録では移っていた）。
// カーソルのある t2 にフォーカスがあるまま、t1 から keep を t2 にして左に割る（mrreview-vi の :MrReviewTree と同じ形）。
// mod は、元の t1 のペインと keep の t2 のペインを、どちらも pane.focus を 1 回だけ打って focused() を読み直して引き、割って t2 のペインへ戻す。
async function caseSplitFocusLag() {
  reset({ sizes: SPLIT_SIZES, noPaneIds: true, focusLag: 70 });
  splitScene({ cw: 8 });
  await start();
  H.focused = { pane: "p2", terminal: "m1/t2", tab: "tab1" };
  const r = await splitAsk("t1", "s1", { direction: "left", size: 22, keep: "t2" });
  check(
    "focus-lag: フォーカスの無い端末からの split が成功する",
    r.t1 !== null && r.body && !r.body.error && !r.body.focus_error && r.body.terminal === "t9",
    JSON.stringify(r.body),
  );
  if (r.t1 === null) return;
  const runs = H.calls.filter((c) => c.on === "run" && c.t >= r.t0 && c.args[0] !== "pane.resize").map((c) => c.args);
  check(
    "focus-lag: t1 へ 1 回移して割り、入れ替え、t2 へ 1 回移して引いた t2 のペインへ戻す",
    runs.length === 5 &&
      runs[0][0] === "pane.focus" && runs[0][1]?.terminal === "m1/t1" &&
      runs[1][0] === "pane.split" && runs[1][1]?.pane === "p1" &&
      runs[2][0] === "pane.swap" &&
      runs[3][0] === "pane.focus" && runs[3][1]?.terminal === "m1/t2" &&
      runs[4][0] === "pane.focus" && runs[4][1]?.pane === "p2",
    JSON.stringify(runs),
  );
  await sleep(150);
  check("focus-lag: フォーカスは t2 のペインに残る", H.focused.pane === "p2", JSON.stringify(H.focused));
}

// focused() がいつまでも元の端末へ移らなければ（#589）、mod は pane.focus を打ち直さずに、上限の間だけ読み直して割らずに誤りを返す。
async function caseSplitFocusNever() {
  reset({ sizes: SPLIT_SIZES, noPaneIds: true, focusLag: 1e9 });
  splitScene({ cw: 8 });
  await start();
  H.focused = { pane: "p2", terminal: "m1/t2", tab: "tab1" };
  const r = await splitAsk("t1", "s1", { direction: "right", keep: "t2" });
  const runs = H.calls.filter((c) => c.on === "run" && c.t >= r.t0).map((c) => c.args);
  check(
    "focus-never: 割らずに誤りを返し、pane.focus は 1 回",
    r.t1 !== null && /no pane shows terminal m1\/t1/.test(r.body?.error ?? "") && runs.length === 1 && runs[0][0] === "pane.focus",
    `${JSON.stringify(r.body)} ${JSON.stringify(runs)}`,
  );
  check("focus-never: 待つのは上限まで", r.t1 !== null && r.t1 - r.t0 < 1500, `${r.t1 - r.t0} ms`);
}

// 下に size 70 で割る（#570。新しいペインを半分より大きくする）。60 行の 70% は 42 行、割った直後は 30 行。1 行は 18 px で、mod は
// settings() の font_size 15 から 1.2 × 15 = 18 px と見込む。新しいペイン（下）の上の境目を上へ 12 × 18 = 216 px 動かす。
async function caseSplitSizeDown() {
  reset({ sizes: SPLIT_SIZES, settings: () => ({ zoom: 1, font_size: 15 }) });
  splitScene({ ch: 18 });
  await start();
  const r = await splitAsk("t1", "s1", { direction: "down", size: 70 });
  check("down: 結果が返り、誤りが無い", r.t1 !== null && r.body && !r.body.error && r.body.terminal === "t9", JSON.stringify(r.body));
  if (r.t1 === null) return;
  const rs = resizesSince(r.t0);
  const d = r.body.diag;
  check("down: 材料", d?.axis === "r" && d?.src === 60 && d?.target === 42 && d?.n1 === 30 && d?.unit?.from === "settings" && d?.unit?.px === 18, JSON.stringify(d));
  check(
    "down: 新しいペインの上の境目を上へ 216 px 動かし、42 行になる",
    rs.length === 1 && rs[0]?.pane === "p9" && rs[0]?.direction === "up" && rs[0]?.px === 216 && d?.why === "done" && H.sizes.get("t9").rows === 42,
    `${JSON.stringify(rs)} ${JSON.stringify(d)}`,
  );
}

// cellsCase は、本体が pane/open の cells（#642）から作る小数の size で今の mod に割らせ、新しいペインが頼んだ大きさ cells 以上、
// most 以下になることを確かめる（mod は変えていない）。size は internal/mux の herdrAppSplitPercent が同じ入力で返す値で、
// TestHerdrAppSplitPaneCells の同じ名前の行が、Go の側でも同じ値になることを確かめる。
// 本体は、mod が狙いと割った直後の差が 1 以内なら動かさないのを見越して、出来上がりが cells を下回らない側の狙いを作る
// （herdrAppSplitTarget）。mod の 1 桁と 1 行の見込みは、settings() の font_size 15 から 9 px と 18 px である。偽の herdr app の本当の
// 1 桁 cw と 1 行 ch は、省けば見込みと同じにし、見込みが外れる場面では変える（PR #646 の再レビューの必須 1）。
// src は割る前の元の端末の桁（direction が down なら行）、cells は上限に収めた新しいペインの桁（行）である。
function cellsCase(name, { direction, src, size, cells, most, cw = 9, ch = 18 }) {
  return named(name, async () => {
    const axis = direction === "down" ? "rows" : "cols";
    reset({ sizes: { t1: { cols: 100, rows: 40, [axis]: src } }, settings: () => ({ zoom: 1, font_size: 15 }) });
    splitScene({ cw, ch });
    await start();
    const r = await splitAsk("t1", "s1", { direction, size });
    check(`${name}: 結果が返り、誤りが無い`, r.t1 !== null && r.body && !r.body.error && r.body.terminal === "t9", JSON.stringify(r.body));
    if (r.t1 === null) return;
    const got = H.sizes.get("t9")?.[axis];
    check(`${name}: ${cells} 以上 ${most} 以下になる`, got >= cells && got <= most, `${got} ${JSON.stringify(r.body.diag)}`);
  });
}

const CELLS_CASES = [
  // PR #646 のレビューの推奨 1 の例。25 行のペインに窓 11 行（ペイン 13 行）を頼む。狙いを 13 にすると、割った直後の 12 行で動かずに 12 行だった。
  cellsCase("caseSplitCellsDown25", { direction: "down", src: 25, size: 56, cells: 13, most: 14 }),
  // 同じレビューの 2 つ目の例。75 桁のペインに 38 桁を頼む（割った直後は 37 桁）。
  cellsCase("caseSplitCellsRight75", { direction: "right", src: 75, size: 52, cells: 38, most: 39 }),
  // 割った直後（40 桁）が cells + 2。狙いの cells + 1 と 1 しか違わず、動かさずに 40 桁のまま（1〜2 桁広く開くのは許す）。
  cellsCase("caseSplitCellsRight80Plus2", { direction: "right", src: 80, size: 48.75, cells: 38, most: 40 }),
  // PR #646 の再レビューの必須 1 の例。298 桁、size 0、cells 147 で、1 桁が本当は 8 px（mod の見込みは 9 px）。
  // 狙いを cells にしていたときは、割った直後の 149 桁から動かしすぎて 146 桁で止まった。
  cellsCase("caseSplitCellsRight298Cw8", { direction: "right", src: 298, size: 49.6644, cells: 147, most: 149, cw: 8 }),
  // 同じ再レビューの例。294 桁、size 0、cells 144、1 桁が本当は 8 px（割った直後は 147 桁で、145 を狙って動かすと見込みが大きく 144 桁で止まる）。
  cellsCase("caseSplitCellsRight294Cw8", { direction: "right", src: 294, size: 49.3197, cells: 144, most: 146, cw: 8 }),
  // 同じ再レビューの例。下に 198 行、size 0、cells 97 行で、1 行が本当は 16 px（mod の見込みは 18 px）。
  cellsCase("caseSplitCellsDown198Ch16", { direction: "down", src: 198, size: 49.4949, cells: 97, most: 99, ch: 16 }),
  // 割った直後（40 桁）が cells なので、cells + 1 の狙いと 1 しか違わず、動かさずに 40 桁のまま。
  cellsCase("caseSplitCellsRight80Close", { direction: "right", src: 80, size: 51.25, cells: 40, most: 41 }),
  // 上限（80 桁の 50%）に当たる。上限を超える狙いにしない。
  cellsCase("caseSplitCellsRight80Limit", { direction: "right", src: 80, size: 50, cells: 40, most: 40 }),
  // 左（右に割ってから入れ替える）。238 桁のペインに 37 桁を頼む。
  cellsCase("caseSplitCellsLeft238", { direction: "left", src: 238, size: 15.9664, cells: 37, most: 38 }),
  // 60 行のペインに窓 11 行（ペイン 13 行）を頼む。
  cellsCase("caseSplitCellsDown60", { direction: "down", src: 60, size: 23.3333, cells: 13, most: 14 }),
];

// 大きさの無い split は、今までどおり pane.resize を呼ばず、結果に diag を書かない（#570）。
async function caseSplitNoSize() {
  reset({ sizes: SPLIT_SIZES });
  splitScene();
  await start();
  const r = await splitAsk("t1", "s1", { direction: "right" });
  check(
    "nosize: 割ったペインを返し、pane.resize を呼ばない",
    r.t1 !== null && r.body?.terminal === "t9" && !r.body.error && r.body.diag === undefined && resizesSince(r.t0).length === 0,
    `${JSON.stringify(r.body)} ${JSON.stringify(resizesSince(r.t0))}`,
  );
}

// pane.resize が誤りになっても、split は割ったペインを返し、フォーカスを戻す（#570）。誤りは diag に残す。
async function caseSplitSizeResizeError() {
  reset({ sizes: SPLIT_SIZES });
  splitScene({ resizeError: true });
  await start();
  const r = await splitAsk("t1", "s1", { direction: "right", size: 22 });
  const d = r.body?.diag;
  check(
    "resize-error: 誤りにせず割ったペインを返す",
    r.t1 !== null && r.body?.terminal === "t9" && !r.body.error && d?.why === "error" && /fake resize failed/.test(d?.steps?.[0]?.error ?? ""),
    JSON.stringify(r.body),
  );
  const runs = H.calls.filter((c) => c.on === "run" && c.t >= r.t0).map((c) => c.args[0]);
  check("resize-error: フォーカスを戻し、pane.resize は 1 回", runs.join(",") === "pane.split,pane.focus,pane.resize", JSON.stringify(runs));
}

// 境目が読みと逆に動いたら（pane.resize の向きの読みが違った）、合わせ直さずに why "wrong-way" を残す（#570）。
async function caseSplitSizeWrongWay() {
  reset({ sizes: SPLIT_SIZES });
  splitScene({ wrongWay: true });
  await start();
  const r = await splitAsk("t1", "s1", { direction: "right", size: 22 });
  const d = r.body?.diag;
  check(
    "wrong-way: 誤りにせず、1 回だけ動かして wrong-way を残す",
    r.t1 !== null && r.body?.terminal === "t9" && !r.body.error && d?.why === "wrong-way" && resizesSince(r.t0).length === 1,
    JSON.stringify(r.body),
  );
}

// 元の端末の桁と行を知らない（hc label が cols と rows を返さない）ときは、境目を動かさずに why "no-src" を残す（#570）。
async function caseSplitSizeNoSrc() {
  reset();
  splitScene();
  await start();
  const r = await splitAsk("t1", "s1", { direction: "right", size: 22 });
  check(
    "no-src: 誤りにせず、動かさない",
    r.t1 !== null && r.body?.terminal === "t9" && !r.body.error && r.body.diag?.why === "no-src" && resizesSince(r.t0).length === 0,
    JSON.stringify(r.body),
  );
}

// 割った直後の新しい端末が、ペインに合わせる前の桁（200 × 120、80 × 24）を 300 ms 返してから 119 桁になる（PR #574 のレビューの必須 1）。
// 右に 22% で、合わせる前の値を n1 にせず、119 桁を n1 にして 52 桁に合わせる。1 桁は 9 px、hc の 1 回は 100 ms（実物の記録に寄せた）。
async function bornCase(cols, rows) {
  reset({ sizes: SPLIT_SIZES, hcMs: 100 });
  splitScene({ cw: 9, born: { cols, rows, ms: 300 } });
  await start();
  // 右で頼む（左は偽の pane.swap が端末の桁をペインの大きさで書き直し、合わせる前の値が消える。PR #574 の再レビューの推奨）。
  const r = await splitAsk("t1", "s1", { direction: "right", size: 22 }, 15000);
  const d = r.body?.diag;
  check(
    `born${cols}: 合わせる前の ${cols} 桁を使わず、119 桁から 52 桁に合わせる`,
    r.t1 !== null && r.body?.terminal === "t9" && !r.body.error && d?.n1 === 119 && d?.why === "done" && H.sizes.get("t9").cols === 52,
    JSON.stringify(r.body),
  );
  check(`born${cols}: 1 桁を正しく測る`, Math.abs((d?.learned ?? 0) - 8.93) < 0.01, JSON.stringify(d));
}

// 新しい端末がペインに合わせる前の 200 桁のまま変わらなければ、pane.resize を呼ばずに半分のまま使い、why "no-new" と最後に読んだ桁を残す。
// 1 桁の px を覚えないので、次の split は仮の 8 px から始める（PR #574 のレビューの必須 1）。
async function caseSplitSizeBornStuck() {
  reset({ sizes: SPLIT_SIZES });
  splitScene({ cw: 9, born: { cols: 200, rows: 120, ms: Infinity } });
  await start();
  const r = await splitAsk("t1", "s1", { direction: "right", size: 22 });
  const d = r.body?.diag;
  check(
    "born-stuck: 誤りにせず、pane.resize を呼ばずに no-new を残す",
    r.t1 !== null && r.body?.terminal === "t9" && !r.body.error && d?.why === "no-new" && d?.n1_seen === 200 && resizesSince(r.t0).length === 0,
    JSON.stringify(r.body),
  );
  splitScene({ cw: 9, first: 10 });
  const r2 = await splitAsk("t2", "s2", { direction: "right", size: 22 });
  check("born-stuck: 次の split は仮の 1 桁から始める", r2.body?.diag?.unit?.from === "default", JSON.stringify(r2.body));
}

// rowScene は、左右に 1 列に並ぶペインを px で持つ偽の herdr app を用意する（#735）。row は左から { id, term, cols } の列で、各ペインの幅は
// cols × cw に端数 3 px を足した px から始める（境目の位置に 1 桁に満たない端数を持たせる）。ペインとペインの間は div px で、herdr app の
// 境目が 1 桁でない（2026-12-21 のオーナーの記録で 4 桁ほど）ことを真似る。端末の桁は floor(px / cw)、行は 60 である。
//   pane.split {direction: right, pane}: pane の右に新しいペインを足し、pane の px から div を引いた残りを半分ずつにする（新しいペインが切り捨て）
//   pane.swap {pane, target}: 2 つのペインの場所を入れ替える（px は場所に付いたまま）
//   pane.resize {direction, pane, px}: pane の direction の側の境目を direction へ px 動かし、pane を広げて隣を狭める（mod の読み）。
//     その側に隣が無ければ誤りを返す。隣は cw まで狭める
// 戻り値の close(term, toLeft) は、term のペインを閉じ、その px と境目の div を、左隣へ toLeft の割合、右隣へ残りを渡す（隣が片方だけなら
// そちらへ全部）。widths() は、端末ごとの今の桁を返す。drag(pane, direction, cells) は、利用者が境目を cells 桁ぶん動かしたことにする。
// scale(r) は、すべてのペインの px を r 倍する（画面の幅が変わったことにする）。
function rowScene({ cw = 8, div = 32, row = [], first = 9 } = {}) {
  const gen = H;
  let next = first;
  const panes = row.map((p) => ({ id: p.id, term: p.term, px: p.cols * cw + 3 }));
  const sync = () => {
    gen.panes = panes.map((p) => ({ id: p.id, terminal: `m1/${p.term}` }));
    for (const p of panes) gen.sizes.set(p.term, { cols: Math.floor(p.px / cw), rows: 60 });
  };
  const at = (id) => panes.findIndex((p) => p.id === id);
  sync();
  gen.runImpl = {
    "pane.split": (args) => {
      const i = at(args.pane);
      if (i < 0) return { error: "fake split: no such pane" };
      const n = next++;
      const room = panes[i].px - div;
      const px = Math.floor(room / 2);
      panes[i].px = room - px;
      panes.splice(i + 1, 0, { id: `p${n}`, term: `t${n}`, px });
      sync();
      return { pane: `p${n}`, terminal: `m1/t${n}` };
    },
    "pane.swap": (args) => {
      const i = at(args.pane);
      const j = at(args.target);
      if (i < 0 || j < 0) return { error: "fake swap: no such panes" };
      const [a, b] = [panes[i], panes[j]];
      [panes[i], panes[j]] = [{ ...b, px: a.px }, { ...a, px: b.px }];
      sync();
      return {};
    },
    "pane.resize": (args) => {
      const i = at(args.pane);
      const j = args.direction === "left" ? i - 1 : args.direction === "right" ? i + 1 : -1;
      if (i < 0 || j < 0 || j >= panes.length) return { error: `fake resize: no border on the ${args.direction} of ${args.pane}` };
      const d = Math.min(args.px, panes[j].px - cw);
      panes[i].px += d;
      panes[j].px -= d;
      sync();
      return {};
    },
  };
  return {
    close(term, toLeft) {
      const i = panes.findIndex((p) => p.term === term);
      if (i < 0) return;
      const give = panes[i].px + div;
      const l = panes[i - 1];
      const r = panes[i + 1];
      if (l && r) {
        const a = Math.round(give * toLeft);
        l.px += a;
        r.px += give - a;
      } else if (l) {
        l.px += give;
      } else if (r) {
        r.px += give;
      }
      panes.splice(i, 1);
      gen.sizes.delete(term);
      sync();
    },
    widths() {
      return Object.fromEntries(panes.map((p) => [p.term, Math.floor(p.px / cw)]));
    },
    paneOf(term) {
      return panes.find((p) => p.term === term)?.id ?? null;
    },
    drag(pane, direction, cells) {
      gen.runImpl["pane.resize"]({ pane, direction, px: cells * cw });
    },
    scale(r) {
      for (const p of panes) p.px = Math.floor(p.px * r);
      sync();
    },
  };
}

// restoreOpen は、ファイルの端末 t1 から左に版を開く依頼を書き、結果を待って { r, term（新しい端末）, d（diag） } を返す（#735）。
// restore があれば依頼に入れる（本体の server が、前の版が閉じる直前の幅から作る）。
async function restoreOpen(id, restore, limit = 15000) {
  const r = await splitAsk("t1", id, restore ? { direction: "left", restore } : { direction: "left" }, limit);
  return { r, term: r.body?.terminal ?? null, d: r.body?.diag ?? null };
}

// restoreOf は、桁 w（端末ごと）の並びで版 ver が閉じる直前に、本体の server が作る restore を返す（版とファイル t1 の桁、閉じる版、
// ほかのペインの桁。木 t2 は server に繋いだ部品の client なので、server が幅を知っている）。
function restoreOf(w, ver) {
  const others = {};
  for (const [t, c] of Object.entries(w)) if (t !== ver && t !== "t1") others[t] = c;
  return { new: w[ver], from: w.t1, gone: ver, others };
}

// restoreCycles は、左から「木 t2、版、ファイル t1」の並びで、版を閉じて開き直すことを 3 回くり返し、ファイルと木の桁が変わらず、
// 開き直した版が閉じる直前の版の桁と 1 桁の内になることを確かめる（#735 の受入条件 1）。toLeft は、閉じた版の幅を木へ渡す割合である
// （1 なら全部が木へ、0.6 なら木とファイルに分かれる。2026-12-21 のオーナーの記録の 11:20:29 と 11:20:15 に当たる）。
// 最初の版は restore 無しで開く（本体が前の版を知らない）。木が無い（tree が false）なら「版、ファイル」の並びで同じことをする。
// cw は偽の herdr app の本当の 1 桁の px で、mod の 1 桁の見込み（仮の 8 px）と違ってもよい。hcMs は偽の hc の 1 回にかかる長さである。
// late があれば、版のペインを依頼を書いてから late ms 後に閉じる（本体は版の client が終わったのを見て依頼を書くが、ペインはその後に閉じる）。
function restoreCyclesCase(name, { toLeft = 1, tree = true, cw = 8, hcMs = 0, late = 0, drag = null }) {
  return named(name, async () => {
    reset({ sizes: {}, hcMs });
    const row = tree ? [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] : [{ id: "p1", term: "t1", cols: 300 }];
    const s = rowScene({ cw, row });
    await start();
    const o = await restoreOpen("v0", null);
    check(`${name}: 最初の版が開く`, o.r.t1 !== null && o.term && !o.r.body?.error, JSON.stringify(o.r.body));
    if (!o.term) return;
    let ver = o.term;
    if (drag) {
      // 利用者が、版を開いている間に、版とファイルの境目と、木と版の境目を動かす（受入条件 2）。
      s.drag(s.paneOf(ver), "right", drag.mid);
      if (tree) s.drag(s.paneOf(ver), "left", drag.left);
    }
    // 偽の herdr app は、本物と同じくペインの px に 1 桁に満たない端数を持ち、閉じたペインの px を端数ごと渡す。mod はファイルと木の桁を
    // 読んで合わせ、版はその残りなので、版は閉じる直前と 1 桁違うことがある。木とファイルは閉じる直前の桁のままであることを見る。
    const tree0 = s.widths().t2;
    for (let i = 1; i <= 3; i++) {
      const before = s.widths();
      const restore = restoreOf(before, ver);
      if (late > 0) {
        const v = ver;
        setTimeout(() => H.alive && s.close(v, toLeft), late);
      } else {
        s.close(ver, toLeft);
      }
      const x = await restoreOpen(`v${i}`, restore);
      const after = s.widths();
      const ok = x.term && !x.r.body?.error && after.t1 === before.t1 && Math.abs(after[x.term] - before[ver]) <= 1 && (!tree || after.t2 === tree0);
      check(
        `${name}: ${i} 回目に開き直しても、ファイル ${before.t1} 桁${tree ? `、木 ${tree0} 桁` : ""}のままで、版は ${before[ver]} 桁と 1 桁の内`,
        ok,
        `before ${JSON.stringify(before)} after ${JSON.stringify(after)} diag ${JSON.stringify(x.d)}`,
      );
      check(`${name}: ${i} 回目の diag に狙いと結果がある`, x.d?.why === "done" && x.d?.restore?.new === before[ver] && x.d?.f_end === after.t1 && (x.d?.l_end === undefined || x.d.l_end === after.t2), JSON.stringify(x.d));
      if (!x.term) return;
      ver = x.term;
    }
  });
}

const RESTORE_CASES = [
  restoreCyclesCase("caseRestoreToTree", { toLeft: 1 }),
  restoreCyclesCase("caseRestoreShared", { toLeft: 0.6 }),
  restoreCyclesCase("caseRestoreToFile", { toLeft: 0 }),
  restoreCyclesCase("caseRestoreNoTree", { tree: false }),
  // 偽の hc の 1 回を実物に近い 90 ms（行きと戻りの 20 ms ずつと処理の 50 ms）にし、本当の 1 桁を mod の仮の 8 px より小さい 7 px にする
  // （見込みが大きすぎても、木を狙いより狭めない）。版のペインは依頼の 200 ms 後に閉じる（mod は閉じ切るのを待ってから割る）。
  restoreCyclesCase("caseRestoreSlowHc", { toLeft: 1, cw: 7, hcMs: 50, late: 200 }),
  restoreCyclesCase("caseRestoreCell9", { toLeft: 0.6, cw: 9 }),
  // 版を開いている間に、版とファイルの境目を右へ 20 桁、木と版の境目を左へ 10 桁動かす。開き直すと動かした後の幅になる（受入条件 2）。
  restoreCyclesCase("caseRestoreDragged", { toLeft: 1, drag: { mid: 20, left: 10 } }),
  restoreCyclesCase("caseRestoreDraggedShared", { toLeft: 0.6, drag: { mid: -15, left: 10 } }),
];

// 版を閉じた後に画面の幅が変わる（すべてのペインを 0.7 倍にする）と、和が閉じたペインの幅の内に収まらないので、左の境目（木）は
// 動かさず、真ん中の境目を版とファイルの比で分ける（mode "ratio"。#735）。誤りにはしない。
async function caseRestoreRatio() {
  reset({ sizes: {} });
  const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] });
  await start();
  const o = await restoreOpen("v0", null);
  if (!o.term) return check("ratio: 最初の版が開く", false, JSON.stringify(o.r.body));
  const before = s.widths();
  s.close(o.term, 1);
  s.scale(0.7);
  const mid = s.widths();
  const x = await restoreOpen("v1", restoreOf(before, o.term));
  const after = s.widths();
  checkRatio("ratio", s, x, before, mid, after, o.term);
}

// checkRatio は、開き直した結果 x が、誤りにせず、左の境目を動かさず（木 t2 は割る前 mid のまま）、版とファイルを閉じる前 before の比で
// 分けた（mode "ratio"）ことを確かめる（#735。PR #739 のレビューの必須 1）。
function checkRatio(name, s, x, before, mid, after, ver) {
  const rs = resizesSince(x.r.t0);
  const sum = after[x.term] + after.t1;
  const want = Math.round((sum * before.t1) / (before[ver] + before.t1));
  check(
    `${name}: 誤りにせず、木は動かさず、版とファイルを閉じる前の比で分ける`,
    x.term && !x.r.body?.error && x.d?.mode === "ratio" && after.t2 === mid.t2 && rs.every((a) => a.pane !== "p2" && (a.direction !== "left" || a.pane === "p1")) &&
      Math.abs(after.t1 - want) <= 1,
    `before ${JSON.stringify(before)} mid ${JSON.stringify(mid)} after ${JSON.stringify(after)} want t1 ${want} diag ${JSON.stringify(x.d)}`,
  );
}

// 版を閉じた後、開き直す前に画面の幅が変わる（PR #739 のレビューの必須 1 の場面。木 39 桁とファイル 348 桁から版を開き、閉じた幅を toLeft の
// 割合で木へ渡し、画面を scale 倍にする）。ペインが受け取った桁の和が閉じた版の幅と合わないので、木を動かさずに比で分ける。
// 直す前の mod は、和の不足を木が受け取った分とみて左の境目を動かし、木を 1 桁まで潰した（0.85 倍）か、19 桁にした（0.95 倍）。
function shrinkCase(name, toLeft, scale) {
  return named(name, async () => {
    reset({ sizes: {} });
    const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] });
    await start();
    const o = await restoreOpen("v0", null);
    if (!o.term) return check(`${name}: 最初の版が開く`, false, JSON.stringify(o.r.body));
    const before = s.widths();
    s.close(o.term, toLeft);
    s.scale(scale);
    const mid = s.widths();
    const x = await restoreOpen("v1", restoreOf(before, o.term));
    checkRatio(name, s, x, before, mid, s.widths(), o.term);
  });
}

// 利用者が herdr app で版のペインを直接閉じた（PR #739 のレビューの必須 1 の 2 つ目の場面）。本体の server は版の client が生きている間の
// 幅を覚える（leftWidths。規則 3）ので、restore は閉じる直前の幅で、閉じた幅を木へ 6 割渡したなら木から戻る（stale が偽）。
// stale が真なら、server が閉じた後の広がった幅（ファイル、木）を覚えてしまった場合を真似る。和が合わないので、木を動かさずに比で分ける
// （直す前の mod は、木を 1 桁まで潰した）。
function userClosedCase(name, stale) {
  return named(name, async () => {
    reset({ sizes: {} });
    const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] });
    await start();
    const o = await restoreOpen("v0", null);
    if (!o.term) return check(`${name}: 最初の版が開く`, false, JSON.stringify(o.r.body));
    const before = s.widths();
    s.close(o.term, 0.6);
    const mid = s.widths();
    const restore = restoreOf(before, o.term);
    if (stale) Object.assign(restore, { from: mid.t1, others: { t2: mid.t2 } });
    const x = await restoreOpen("v1", restore);
    const after = s.widths();
    if (stale) {
      checkRatio(name, s, x, { ...before, t1: mid.t1 }, mid, after, o.term);
      return;
    }
    check(
      `${name}: 木 ${before.t2} 桁とファイル ${before.t1} 桁に戻る`,
      x.term && !x.r.body?.error && after.t1 === before.t1 && after.t2 === before.t2 && x.d?.mode === "exact",
      `before ${JSON.stringify(before)} mid ${JSON.stringify(mid)} after ${JSON.stringify(after)} diag ${JSON.stringify(x.d)}`,
    );
  });
}

// 前の版のペインが、依頼を書いた 300 ms 後（mod が引き受けて割るより後）に閉じる（PR #739 のレビューの推奨 2）。mod は閉じ切るのを待って
// から割るので、木とファイルが閉じる直前の桁に戻る。待たずに割ると、閉じたペインの幅が割った後のペインへ渡り、合わない（waitGone を
// すぐ戻す写しで落ちることを確かめた）。
async function caseRestoreLateClose() {
  reset({ sizes: {} });
  const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] });
  await start();
  const o = await restoreOpen("v0", null);
  if (!o.term) return check("late-close: 最初の版が開く", false, JSON.stringify(o.r.body));
  const before = s.widths();
  setTimeout(() => H.alive && s.close(o.term, 1), 300);
  const x = await restoreOpen("v1", restoreOf(before, o.term));
  const after = s.widths();
  check(
    "late-close: 前の版が閉じ切るのを待って割り、木とファイルが閉じる直前の桁に戻る",
    x.term && !x.r.body?.error && x.d?.gone?.state === "gone" && x.d?.gone?.ms >= 200 && after.t1 === before.t1 && after.t2 === before.t2,
    `before ${JSON.stringify(before)} after ${JSON.stringify(after)} diag ${JSON.stringify(x.d)}`,
  );
}

// 前の版のペインが閉じないまま（gone の端末を出すペインが残る）なら、mod は 500 ms まで待ってから、幅を合わせずに半分のまま割る（#735）。
// 誤りにはしない。
async function caseRestoreStillOpen() {
  reset({ sizes: {} });
  const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] });
  await start();
  const o = await restoreOpen("v0", null);
  if (!o.term) return check("still-open: 最初の版が開く", false, JSON.stringify(o.r.body));
  const w = s.widths();
  const x = await restoreOpen("v1", restoreOf(w, o.term));
  check(
    "still-open: 待った後に、合わせずに割り、誤りにしない",
    x.term && !x.r.body?.error && x.d?.why === "still-open" && x.d?.gone?.state === "open" && x.d?.gone?.ms >= 450 && resizesSince(x.r.t0).length === 0,
    JSON.stringify(x.r.body),
  );
}

// restore を読まない古い mod（restore を無いものとして扱う写し）は、restore のある依頼でも、今までどおり半分のまま割り、誤りにしない（#735）。
// mod を写し直す前に、新しい本体が restore を送る組に当たる。
async function caseRestoreOldMod() {
  const src = await readFile(join(tmp, "main.js"), "utf8");
  const old = src.replace(/const restore = req\.direction === "left" && req\.restore[^;]*;/, "const restore = null;");
  if (old === src) return check("old-mod: main.js から restore を外せる", false, "形が変わった");
  await writeFile(join(tmp, "main_norestore.js"), old);
  reset({ sizes: {} });
  const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] });
  await start("main_norestore.js");
  const o = await restoreOpen("v0", null);
  if (!o.term) return check("old-mod: 最初の版が開く", false, JSON.stringify(o.r.body));
  const w = s.widths();
  s.close(o.term, 1);
  const x = await restoreOpen("v1", restoreOf(w, o.term));
  check(
    "old-mod: 半分のまま割り、誤りにせず、境目を動かさない",
    x.term && !x.r.body?.error && x.r.body?.diag === undefined && resizesSince(x.r.t0).length === 0,
    JSON.stringify(x.r.body),
  );
}

// 版を開き直し、0.3 秒後に版が閉じ、また開き直す、を 5 回くり返す（#735。PR #739 の再レビューの必須 1）。本体の server は、開き直してから
// 1 秒の内に閉じた版では、client の大きさの知らせ（mod の合わせの途中の桁）でなく、mod が結果に書いた合わせた後の桁（diag の f_end と
// n_est）を閉じる直前の幅として覚える。ここでは server の代わりに、前の回の結果の diag から次の restore を作る（木 t2 は server が部品の
// client の知らせで知る今の桁）。ファイルと木は最初の閉じる直前の桁のまま、版は 1 桁の内であることを見る。n_est が無ければ落ちる。
function quickCyclesCase(name, toLeft) {
  return named(name, async () => {
    reset({ sizes: {} });
    const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] });
    await start();
    const o = await restoreOpen("v0", null);
    if (!o.term) return check(`${name}: 最初の版が開く`, false, JSON.stringify(o.r.body));
    const first = s.widths();
    let ver = o.term;
    let restore = restoreOf(first, ver);
    for (let i = 1; i <= 5; i++) {
      s.close(ver, toLeft);
      const x = await restoreOpen(`v${i}`, restore);
      const after = s.widths();
      check(
        `${name}: ${i} 回目に開き直しても、ファイル ${first.t1} 桁、木 ${first.t2} 桁のままで、版は ${first[o.term]} 桁と 1 桁の内`,
        x.term && !x.r.body?.error && after.t1 === first.t1 && after.t2 === first.t2 && Math.abs(after[x.term] - first[o.term]) <= 1,
        `after ${JSON.stringify(after)} restore ${JSON.stringify(restore)} diag ${JSON.stringify(x.d)}`,
      );
      if (!x.term) return;
      check(`${name}: ${i} 回目の結果に f_end と n_est がある`, Number.isInteger(x.d?.f_end) && Number.isInteger(x.d?.n_est), JSON.stringify(x.d));
      ver = x.term;
      restore = { new: x.d?.n_est, from: x.d?.f_end, gone: ver, others: { t2: s.widths().t2 } };
      await sleep(300);
    }
  });
}

// 本当の 1 桁が 6 px（mod の仮の見込みは 8 px）で、左隣を狭める 1 回目が行き過ぎる（#735。PR #739 の再レビューの推奨 1）。mod は左隣の
// 桁を読み、左隣のペインの右の境目を右へ動かして戻すので、木は閉じる直前の 39 桁に戻る。戻す向き（grow）を外した写しでは、木が狭まったまま
// 残る。境目は 24 px（4 桁）にする（32 px では約 5 桁で、割った直後の桁が半分の見込みを外れる。推奨 2）。
async function caseRestoreOvershoot() {
  reset({ sizes: {} });
  const s = rowScene({ cw: 6, div: 24, row: [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] });
  await start();
  const o = await restoreOpen("v0", null);
  if (!o.term) return check("overshoot: 最初の版が開く", false, JSON.stringify(o.r.body));
  const before = s.widths();
  s.close(o.term, 1);
  const x = await restoreOpen("v1", restoreOf(before, o.term));
  const after = s.widths();
  const back = (x.d?.steps ?? []).some((st) => st.border === "left" && st.pane === "left");
  check(
    "overshoot: 行き過ぎた左隣を戻し、木とファイルが閉じる直前の桁に戻る",
    x.term && !x.r.body?.error && back && after.t2 === before.t2 && after.t1 === before.t1,
    `before ${JSON.stringify(before)} after ${JSON.stringify(after)} diag ${JSON.stringify(x.d)}`,
  );
}

// 版を開いた後に利用者が境目を動かし、0.3 秒後に拡張機能が版を閉じる（#735。PR #739 の 3 回目のレビューの必須 1 の場面 A）。
// 本体の server は、版の client を終わらせ始めた時点の幅（動かした後の幅）を覚える（規則 1。server の側は TestLeftWidthsServerEndAfterDrag）
// ので、ここでは server の代わりに、閉じる直前の今の桁を restore にする（偽の herdr app に server は無く、待つ長さは振る舞いに効かない）。閉じた幅は木へ全部渡す。開き直すと、木は閉じる直前の桁、版とファイルは動かした後の桁になる。その後、開き直して 0.3 秒後に
// 閉じることを 5 回くり返しても（場面 B。restore は前の回の結果の diag から作る）、ファイルと木は狭まり続けない。
// drag は、境目を動かすペインと向きと桁 [pane, direction, cells] である。
function dragCloseCase(name, drag) {
  return named(name, async () => {
    reset({ sizes: {} });
    const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] });
    await start();
    const o = await restoreOpen("v0", null);
    if (!o.term) return check(`${name}: 最初の版が開く`, false, JSON.stringify(o.r.body));
    await sleep(200);
    const [pane, direction, cells] = drag;
    s.drag(pane === "ver" ? s.paneOf(o.term) : pane, direction, cells);
    await sleep(300);
    const before = s.widths();
    s.close(o.term, 1);
    const x = await restoreOpen("v1", restoreOf(before, o.term));
    const after = s.widths();
    check(
      `${name}: 開き直すと、木 ${before.t2} 桁、ファイル ${before.t1} 桁、版 ${before[o.term]} 桁（1 桁の内）になる`,
      x.term && !x.r.body?.error && after.t2 === before.t2 && after.t1 === before.t1 && Math.abs(after[x.term] - before[o.term]) <= 1,
      `before ${JSON.stringify(before)} after ${JSON.stringify(after)} diag ${JSON.stringify(x.d)}`,
    );
    if (!x.term) return;
    let ver = x.term;
    let restore = { new: x.d?.n_est, from: x.d?.f_end, gone: ver, others: { t2: s.widths().t2 } };
    for (let i = 2; i <= 6; i++) {
      await sleep(300);
      s.close(ver, 1);
      const y = await restoreOpen(`v${i}`, restore);
      const w = s.widths();
      check(
        `${name}: ${i} 回目に 0.3 秒で開き直しても、木 ${before.t2} 桁、ファイル ${before.t1} 桁のまま`,
        y.term && !y.r.body?.error && w.t2 === before.t2 && w.t1 === before.t1,
        `after ${JSON.stringify(w)} restore ${JSON.stringify(restore)} diag ${JSON.stringify(y.d)}`,
      );
      if (!y.term) return;
      ver = y.term;
      restore = { new: y.d?.n_est, from: y.d?.f_end, gone: ver, others: { t2: s.widths().t2 } };
    }
  });
}

// resizeAsk は、端末 from から resize を頼み（#736。本体の HerdrApp.ResizePanes と同じく、panes は端末、狙いの桁、今の桁）、
// { t0, t1, body } を返す。
async function resizeAsk(from, id, panes, limit = 15000) {
  const t0 = ask(from, id, { op: "resize", focus: false, panes });
  const t1 = await waitReply(from, id, limit);
  return { t0, t1, body: H.bodies.get(id) ?? null };
}

// layoutTargets は、今の桁 w の端末 terms の並びで、最初の端末を合計の pct % にし、残りを等分する狙いを、本体の resizeTargets と同じ
// 規則で返す（#736。mrreview-vi の :MrReviewLayout の形）。
function layoutTargets(w, terms, pct) {
  const total = terms.reduce((s, t) => s + w[t], 0);
  const first = Math.floor((total * pct + 50) / 100);
  const rest = total - first;
  const k = terms.length - 1;
  return [first, ...Array.from({ length: k }, (_, j) => Math.floor((rest * (j + 1)) / k) - Math.floor((rest * j) / k))];
}

// resizeCase は、左から「シェル t5、木 t2、版 t3、ファイル t1」の並びで、木と版の幅を手で崩した後、木、版、ファイルを resize で
// 木を合計の pct %、版とファイルを残りの半分ずつにできることを確かめる（#736 の受入条件 2）。最初のペイン（木）は狙いの桁、版とファイルは
// 狙いと 1 桁の内で、シェルの幅は変わらず、シェルと木の間の境目を動かさない。cw は本当の 1 桁の px（mod の仮の見込みは 8 px）、
// hcMs は偽の hc の 1 回の長さ、tree は崩した後の木の桁である。結果の cells は動かした後の桁で、diag に狙いと各境目の結果がある。
function resizeCase(name, { cw = 8, hcMs = 0, tree = 50, pct = 25 } = {}) {
  return named(name, async () => {
    reset({ sizes: {}, hcMs });
    const row = [
      { id: "p5", term: "t5", cols: 30 },
      { id: "p2", term: "t2", cols: tree },
      { id: "p3", term: "t3", cols: 30 },
      { id: "p1", term: "t1", cols: 300 - tree },
    ];
    const s = rowScene({ cw, row });
    await start();
    const before = s.widths();
    const terms = ["t2", "t3", "t1"];
    const want = layoutTargets(before, terms, pct);
    const r = await resizeAsk("t2", "z1", terms.map((t, i) => ({ terminal: t, cells: want[i], now: before[t] })));
    const after = s.widths();
    const got = terms.map((t) => after[t]);
    const rs = resizesSince(r.t0);
    check(
      `${name}: 木は ${want[0]} 桁、版とファイルは ${want[1]}、${want[2]} 桁と 1 桁の内になり、シェルは ${before.t5} 桁のまま`,
      r.t1 !== null && !r.body?.error && got[0] === want[0] && Math.abs(got[1] - want[1]) <= 1 && Math.abs(got[2] - want[2]) <= 1 && after.t5 === before.t5,
      `before ${JSON.stringify(before)} after ${JSON.stringify(after)} want ${JSON.stringify(want)} body ${JSON.stringify(r.body)}`,
    );
    check(
      `${name}: シェルと木の間の境目を動かさない`,
      rs.length > 0 && rs.every((a) => a.pane !== "p5" && !(a.pane === "p2" && a.direction === "left")),
      JSON.stringify(rs),
    );
    check(`${name}: 結果の cells は動かした後の桁`, JSON.stringify(r.body?.cells) === JSON.stringify(got), JSON.stringify(r.body));
    check(
      `${name}: diag に狙い、境目ごとの結果、段ごとの長さがある`,
      r.body?.diag?.why === "done" && JSON.stringify(r.body.diag.target) === JSON.stringify(want) && r.body.diag.borders?.length === 2 && r.body.diag.ms?.move >= 0,
      JSON.stringify(r.body?.diag),
    );
    console.log(`     ${name}: 依頼から結果まで ${r.t1 - r.t0} ms（hcMs ${hcMs}、境目を動かした回数 ${r.body?.diag?.steps?.length}）`);
  });
}

// 端末が隣り合っていない（シェルと版の間に木がある）と、境目を動かしても版の桁が変わらないので、layout を真にして誤りを返す（#736）。
async function caseResizeNotAdjacent() {
  reset({ sizes: {} });
  const s = rowScene({ row: [{ id: "p5", term: "t5", cols: 30 }, { id: "p2", term: "t2", cols: 50 }, { id: "p3", term: "t3", cols: 30 }, { id: "p1", term: "t1", cols: 186 }] });
  await start();
  const w = s.widths();
  const r = await resizeAsk("t5", "z1", [
    { terminal: "t5", cells: 50, now: w.t5 },
    { terminal: "t3", cells: 10, now: w.t3 },
  ]);
  check(
    "not-adjacent: 隣り合っていない端末は layout の誤りにする",
    r.t1 !== null && r.body?.layout === true && /not side by side/.test(r.body?.error ?? "") && r.body?.diag?.why === "not-adjacent",
    JSON.stringify(r.body),
  );
}

// 端末を出すペインが無い（閉じた）と、境目を動かさずに誤りを返す（#736）。
async function caseResizeNoPane() {
  reset({ sizes: {} });
  const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 50 }, { id: "p1", term: "t1", cols: 186 }] });
  await start();
  const w = s.widths();
  const r = await resizeAsk("t2", "z1", [
    { terminal: "t2", cells: 40, now: w.t2 },
    { terminal: "t7", cells: 196, now: 186 },
  ]);
  check(
    "no-pane: 端末を出すペインが無ければ動かさずに誤りにする",
    r.t1 !== null && /no pane shows terminal m1\/t7/.test(r.body?.error ?? "") && resizesSince(r.t0).length === 0,
    JSON.stringify(r.body),
  );
}

// resize を知らない古い mod（resize の分岐を外した写し）は、unknown op の誤りをすぐ返す（#736）。本体はこれで、拡張機能に対応していない
// 誤りを返す（固まらない）。
async function caseResizeOldMod() {
  const src = await readFile(join(tmp, "main.js"), "utf8");
  const old = src.replace('case "resize":\n        return await resizePanes(on, req, cur);', "");
  if (old === src) return check("resize-old-mod: main.js から resize を外せる", false, "形が変わった");
  await writeFile(join(tmp, "main_noresize.js"), old);
  reset({ sizes: {} });
  const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 50 }, { id: "p1", term: "t1", cols: 186 }] });
  await start("main_noresize.js");
  const w = s.widths();
  const r = await resizeAsk("t2", "z1", [
    { terminal: "t2", cells: 40, now: w.t2 },
    { terminal: "t1", cells: 196, now: w.t1 },
  ]);
  check(
    "resize-old-mod: unknown op の誤りを返し、境目を動かさない",
    r.t1 !== null && r.body?.error === "unknown op resize" && resizesSince(r.t0).length === 0,
    JSON.stringify(r.body),
  );
}

// resize で木、版、ファイルを合わせた後に、版を閉じて開き直す（#736 と #735）。本体の server は、閉じる直前の幅（resize の後の幅）を
// restore に入れるので、開き直しても、木は resize の後の桁、版とファイルは resize の後の桁（版は 1 桁の内）になる。
async function caseResizeThenReopen() {
  reset({ sizes: {} });
  const s = rowScene({ row: [{ id: "p2", term: "t2", cols: 39 }, { id: "p1", term: "t1", cols: 348 }] });
  await start();
  const o = await restoreOpen("v0", null);
  if (!o.term) return check("resize-reopen: 最初の版が開く", false, JSON.stringify(o.r.body));
  s.drag(s.paneOf(o.term), "left", 25);
  const before = s.widths();
  const terms = ["t2", o.term, "t1"];
  const want = layoutTargets(before, terms, 20);
  const r = await resizeAsk("t2", "z1", terms.map((t, i) => ({ terminal: t, cells: want[i], now: before[t] })));
  const resized = s.widths();
  if (r.body?.error || resized.t2 !== want[0]) return check("resize-reopen: resize で合わせられる", false, JSON.stringify(r.body));
  s.close(o.term, 1);
  const x = await restoreOpen("v1", restoreOf(resized, o.term));
  const after = s.widths();
  check(
    `resize-reopen: 開き直しても木 ${resized.t2} 桁、ファイル ${resized.t1} 桁のままで、版は ${resized[o.term]} 桁と 1 桁の内`,
    x.term && !x.r.body?.error && after.t2 === resized.t2 && after.t1 === resized.t1 && Math.abs(after[x.term] - resized[o.term]) <= 1,
    `before ${JSON.stringify(before)} resized ${JSON.stringify(resized)} after ${JSON.stringify(after)} diag ${JSON.stringify(x.d)}`,
  );
}

// columnScene は、左右に並ぶ列 cols（[{ px（列の幅の px）, panes: [{ id, term }]（上から積んだペイン） }]）の偽の herdr app を作る（#736）。
// 同じ列のペインは同じ幅で、pane.resize {pane, direction, px} は、pane の列の direction の側の境目を direction へ動かす（列ごと広がる）。
// 隣の列は cw まで狭める。widths() は端末ごとの桁を返す。
// lag は、端末ごとの、境目を動かしてから hc get が返す桁が変わるまでの遅れ（ms）である（PR #743 の再レビューの必須 1。herdr app は
// 端末の桁を遅れて変える。#570）。
function columnScene({ cw = 8, cols = [], lag = {} } = {}) {
  const gen = H;
  const sync = (delayed = false) => {
    gen.panes = cols.flatMap((c) => c.panes.map((p) => ({ id: p.id, terminal: `m1/${p.term}` })));
    for (const c of cols) {
      for (const p of c.panes) {
        const v = { cols: Math.floor(c.px / cw), rows: 30 };
        if (delayed && lag[p.term] > 0) setTimeout(() => gen.alive && gen.sizes.set(p.term, v), lag[p.term]);
        else gen.sizes.set(p.term, v);
      }
    }
  };
  sync();
  gen.runImpl = {
    "pane.resize": (args) => {
      const i = cols.findIndex((c) => c.panes.some((p) => p.id === args.pane));
      const j = args.direction === "left" ? i - 1 : args.direction === "right" ? i + 1 : -1;
      if (i < 0 || j < 0 || j >= cols.length) return { error: `fake resize: no border on the ${args.direction} of ${args.pane}` };
      const d = Math.min(args.px, cols[j].px - cw);
      cols[i].px += d;
      cols[j].px -= d;
      sync(true);
      return {};
    },
  };
  return {
    widths() {
      return Object.fromEntries(cols.flatMap((c) => c.panes.map((p) => [p.term, Math.floor(c.px / cw)])));
    },
  };
}

// refuseCase は、指した並びが隣り合っていない（間に別のペインがある、順が逆、上下に割った列をまたぐ）依頼を、layout の誤りで断り、
// どのペインも動かす前の桁のままであることを確かめる（#736。PR #743 のレビューの必須 1 と推奨 1）。
// cols は columnScene の列（1 列 1 ペインなら左右の並び）、terms は指す端末、cells は狙いの桁（本体の resizeTargets が決めたもの）である。
function refuseCase(name, { cw = 8, hcMs = 0, lag = {}, cols, terms, cells }) {
  return named(name, async () => {
    reset({ sizes: {}, hcMs });
    const s = columnScene({ cw, lag, cols: cols.map((c) => ({ px: c.cols * cw + 3, panes: c.panes })) });
    await start();
    const before = s.widths();
    const r = await resizeAsk(terms[0], "z1", terms.map((t, i) => ({ terminal: t, cells: cells[i], now: before[t] })));
    const after = s.widths();
    check(
      `${name}: layout の誤りで断り、どのペインも動かす前の桁のまま`,
      r.t1 !== null && r.body?.layout === true && /not side by side/.test(r.body?.error ?? "") && !/could not restore/.test(r.body?.error ?? "") &&
        JSON.stringify(after) === JSON.stringify(before),
      `before ${JSON.stringify(before)} after ${JSON.stringify(after)} body ${JSON.stringify(r.body)}`,
    );
  });
}

// col は、1 つのペインだけの列である。
const col = (id, term, cols) => ({ cols, panes: [{ id, term }] });

// passCase は、columnScene の並びで、指した端末の幅を狙いにでき（狙いと 1 桁の内）、ほかのペインの幅は変わらないことを確かめる（#736）。
function passCase(name, { cw = 8, hcMs = 0, lag = {}, cols, terms, cells }) {
  return named(name, async () => {
    reset({ sizes: {}, hcMs });
    const s = columnScene({ cw, lag, cols: cols.map((c) => ({ px: c.cols * cw + 3, panes: c.panes })) });
    await start();
    const before = s.widths();
    const r = await resizeAsk(terms[0], "z1", terms.map((t, i) => ({ terminal: t, cells: cells[i], now: before[t] })));
    const after = s.widths();
    const othersSame = Object.keys(before).filter((t) => !terms.includes(t)).every((t) => after[t] === before[t]);
    check(
      `${name}: 狙い ${JSON.stringify(cells)} と 1 桁の内になり、ほかのペインは変わらない`,
      r.t1 !== null && !r.body?.error && terms.every((t, i) => Math.abs(after[t] - cells[i]) <= 1) && othersSame,
      `before ${JSON.stringify(before)} after ${JSON.stringify(after)} body ${JSON.stringify(r.body)}`,
    );
    console.log(`     ${name}: 依頼から結果まで ${r.t1 - r.t0} ms（hcMs ${hcMs}、遅れ ${JSON.stringify(lag)}）`);
  });
}

// SGVF は、シェル 30、木 50、版 30、ファイル 250 の並びである（狙いは、木 25% で [83, 123, 124]）。
const SGVF = [col("p5", "t5", 30), col("p2", "t2", 50), col("p3", "t3", 30), col("p1", "t1", 250)];

// 端末の桁の知らせが端末ごとに遅れても、隣り合っていれば断らずに狙いの桁にする（PR #743 の再レビューの必須 1。直す前は、ファイルの
// 桁を 150 ms 遅らせると、隣り合っているのに断り、版 32、ファイル 248 のまま残った）。間にシェルがあれば、遅れがあっても断って元のまま。
const RESIZE_LAG_CASES = [
  passCase("caseResizeLagFile150", { lag: { t1: 150 }, cols: SGVF, terms: ["t2", "t3", "t1"], cells: [83, 123, 124] }),
  passCase("caseResizeLagFile400", { lag: { t1: 400 }, cols: SGVF, terms: ["t2", "t3", "t1"], cells: [83, 123, 124] }),
  passCase("caseResizeLagVersion150", { lag: { t3: 150 }, cols: SGVF, terms: ["t2", "t3", "t1"], cells: [83, 123, 124] }),
  passCase("caseResizeLagFile300SlowHc", { hcMs: 50, lag: { t1: 300 }, cols: SGVF, terms: ["t2", "t3", "t1"], cells: [83, 123, 124] }),
  // 遅れが無いときの長さ（並べて比べるため）。
  passCase("caseResizeNoLagSlowHc", { hcMs: 50, cols: SGVF, terms: ["t2", "t3", "t1"], cells: [83, 123, 124] }),
  refuseCase("caseResizeRefuseGapLagFile150", {
    lag: { t1: 150 },
    cols: [col("p2", "t2", 50), col("p5", "t5", 30), col("p3", "t3", 30), col("p1", "t1", 220)],
    terms: ["t2", "t3", "t1"],
    cells: [75, 112, 113],
  }),
  // 版の桁が遅れる。版とファイルの境目を戻した後、版が元の桁に戻るのを待ってから確かめる（待たずに読むと、戻しすぎる）。
  refuseCase("caseResizeRefuseGapLagVersion150", {
    lag: { t3: 150 },
    cols: [col("p2", "t2", 50), col("p5", "t5", 30), col("p3", "t3", 30), col("p1", "t1", 220)],
    terms: ["t2", "t3", "t1"],
    cells: [75, 112, 113],
  }),
  refuseCase("caseResizeRefuseGapLagShell400", {
    lag: { t5: 400 },
    cols: [col("p2", "t2", 50), col("p5", "t5", 30), col("p3", "t3", 30), col("p1", "t1", 220)],
    terms: ["t2", "t3", "t1"],
    cells: [75, 112, 113],
  }),
];

const RESIZE_REFUSE_CASES = [
  ...RESIZE_LAG_CASES,
  // 木 50、シェル 30、版 30、ファイル 220 で、木、版、ファイルを指す（木を 25%）。直す前は、シェルを 5 桁に潰した。
  refuseCase("caseResizeRefuseGap", {
    cols: [col("p2", "t2", 50), col("p5", "t5", 30), col("p3", "t3", 30), col("p1", "t1", 220)],
    terms: ["t2", "t3", "t1"],
    cells: [75, 112, 113],
  }),
  // 木 120、シェル 30、版 30、ファイル 150 で、木を 10%。直す前は、シェルを 1 桁に潰した。
  refuseCase("caseResizeRefuseGapShrink", {
    cols: [col("p2", "t2", 120), col("p5", "t5", 30), col("p3", "t3", 30), col("p1", "t1", 150)],
    terms: ["t2", "t3", "t1"],
    cells: [30, 120, 150],
  }),
  // 実際の並びはシェル、木、版、ファイルで、逆の順（ファイル、版、木）に指す。直す前は、木を 1 桁に潰した。
  refuseCase("caseResizeRefuseReversed", {
    cols: [col("p5", "t5", 30), col("p2", "t2", 50), col("p3", "t3", 30), col("p1", "t1", 250)],
    terms: ["t1", "t3", "t2"],
    cells: [83, 123, 124],
  }),
  // 版、木の順に指す（実際の並びは木、版）。
  refuseCase("caseResizeRefuseSwapped", {
    cols: [col("p2", "t2", 50), col("p3", "t3", 30), col("p1", "t1", 250)],
    terms: ["t3", "t2"],
    cells: [40, 40],
  }),
  // 木の列を上下に割り（木の下にシェル）、木、版、ファイルを指す。木の右の境目を動かすと、シェルの幅も変わる。
  refuseCase("caseResizeRefuseColumn", {
    cols: [{ cols: 50, panes: [{ id: "p2", term: "t2" }, { id: "p6", term: "t6" }] }, col("p3", "t3", 30), col("p1", "t1", 250)],
    terms: ["t2", "t3", "t1"],
    cells: [83, 123, 124],
  }),
  // 木を 1 桁だけ広げる（シェル、木、版、ファイルで、木とファイルを指す）。直す前は Internal error の unmeasured だった（推奨 1）。
  refuseCase("caseResizeRefuseSmall", {
    cols: [col("p5", "t5", 30), col("p2", "t2", 50), col("p3", "t3", 30), col("p1", "t1", 250)],
    terms: ["t2", "t1"],
    cells: [51, 249],
  }),
  // 偽の hc の 1 回を約 90 ms にしても、断って元のまま。
  refuseCase("caseResizeRefuseGapSlowHc", {
    hcMs: 50,
    cols: [col("p2", "t2", 50), col("p5", "t5", 30), col("p3", "t3", 30), col("p1", "t1", 220)],
    terms: ["t2", "t3", "t1"],
    cells: [75, 112, 113],
  }),
  // 当たらない場面: 版とファイル、木とファイル（版が閉じている）。
  passCase("caseResizeVersionFile", {
    cols: [col("p5", "t5", 30), col("p2", "t2", 50), col("p3", "t3", 30), col("p1", "t1", 250)],
    terms: ["t3", "t1"],
    cells: [140, 140],
  }),
  passCase("caseResizeTreeFile", {
    cols: [col("p5", "t5", 30), col("p2", "t2", 70), col("p1", "t1", 250)],
    terms: ["t2", "t1"],
    cells: [64, 256],
  }),
  // 木、版、ファイル（左に何も無い）。
  passCase("caseResizeTreeVersionFile", {
    cols: [col("p2", "t2", 50), col("p3", "t3", 30), col("p1", "t1", 250)],
    terms: ["t2", "t3", "t1"],
    cells: [83, 123, 124],
  }),
];

const RESIZE_CASES = [
  ...RESIZE_REFUSE_CASES,
  resizeCase("caseResizeCell4", { cw: 4 }),
  resizeCase("caseResizeCell5", { cw: 5 }),
  resizeCase("caseResizeCell6", { cw: 6 }),
  resizeCase("caseResizeLayout"),
  // 偽の hc の 1 回を実物に近い 90 ms（行きと戻りの 20 ms ずつと処理の 50 ms）にし、本当の 1 桁を 7 px にする（mod の見込みは 8 px）。
  resizeCase("caseResizeSlowHc", { cw: 7, hcMs: 50 }),
  resizeCase("caseResizeCell9", { cw: 9 }),
  // 狭い木を 80% にする（版の幅より多く動かす。版の右の境目を先に右へ動かす）と、広い木を 10% にする。
  resizeCase("caseResizeGrowTree", { tree: 10, pct: 80 }),
  resizeCase("caseResizeShrinkTree", { tree: 200, pct: 10 }),
  caseResizeNotAdjacent,
  caseResizeNoPane,
  caseResizeOldMod,
  caseResizeThenReopen,
];

// 2 台の PC の herdr app から同じマシンにつなぎ、両方に mod を入れた場面の確かめ（#793。FR-473）。
//
// PAIR_ROUNDS は、1 つの確かめで依頼をくり返す回数である。CI の時間を延ばさないように少なくし、環境変数 MOD_TEST_PAIR_ROUNDS で増やす。
const PAIR_ROUNDS = Number(process.env.MOD_TEST_PAIR_ROUNDS ?? 6);
// PAIR_CLAIMS は、1 つの mod が 1 つの依頼に引き受けの印を書く回数の上限である（main.js の CLAIM_ROUNDS と同じ）。
const PAIR_CLAIMS = 5;

// startPair は、1 台目の mod（fileA）と、別のモジュールとして読み込んだ 2 台目の mod（fileB）を同じマシンに向けて始める。
// 両方が知らせを待ち始めるまで待つ。
async function startPair(fileA = "main.js", fileB = "main.js") {
  const a = await start(fileA);
  const b = await start(join("b", fileB));
  H.mod = a;
  await waitFor(() => H.watchers.length >= 2 && H.inflight === 0);
  return [a, b];
}

// sharedCopy は、引き受けの印を mod ごとに分けない写し（#793 より前の形。どの op も絞らない）を main_shared.js として両方の台に置く。
async function sharedCopy() {
  const src = await readFile(join(tmp, "main.js"), "utf8");
  const shared = src.replace('const EXCLUSIVE = new Set(["split", "resize"]);', "const EXCLUSIVE = new Set();");
  if (shared === src) throw new Error("main.js の EXCLUSIVE を外せない（形が変わった）");
  await writeFile(join(tmp, "main_shared.js"), shared);
  await writeFile(join(tmp, "b", "main_shared.js"), shared);
}

// claimKeys は、端末 term に残っている引き受けの印のラベルの名前を返す。marksIn は、ラベル labels にある依頼 id の mod ごとの印の数である。
const claimKeys = (term) => Object.keys(labelsOf(term)).filter((k) => k.startsWith(CLAIM));
const marksIn = (labels, id) => Object.keys(labels ?? {}).filter((k) => k.startsWith(`${CLAIM}${id}.`)).length;

// runsOf は、時刻 from より後の、herdr app の命令 name の記録を返す。repliesOf は、依頼 id の結果を書いた hc label の記録を返す。
// unclaimsOf は、依頼 id から降りた（自分の印だけを消した）hc label の記録を返す。
const runsOf = (name, from = 0) => H.calls.filter((c) => c.on === "run" && c.t >= from && c.args[0] === name);
const repliesOf = (id) => H.calls.filter((c) => c.on === "m1" && c.args[0] === "label" && c.args.some((a) => a.startsWith(`${RES}${id}=`)));
const unclaimsOf = (id) =>
  H.calls.filter((c) => c.on === "m1" && c.args[0] === "label" && c.args.length === 3 && c.args[2].startsWith(`${CLAIM}${id}.`) && c.args[2].endsWith("="));

// pairSplits は、pane.split に ms かけ、新しいペインと端末の番地を返す偽物を入れる。
function pairSplits(ms) {
  let n = 100;
  H.runDelay["pane.split"] = ms;
  H.runImpl["pane.split"] = () => {
    n++;
    return { pane: `p${n}`, terminal: `m1/t${n}` };
  };
}

// splitsFor は、依頼 id の pane.split の記録を返す（pairAsk が argv に番号を入れる）。
const splitsFor = (id) => runsOf("pane.split").filter((c) => c.args[1].argv?.[0] === id);
const pairAsk = (id) => ask("t1", id, { op: "split", direction: "right", argv: [id], focus: false });

// pairSplitCase は、2 つの mod に split を PAIR_ROUNDS 回頼み、どの回も pane.split が 1 回、結果が 1 回で、印が残らないことを確かめる。
// sideMs は台ごとの hcMs で、hc の 1 往復はそれに 40 ms を足した長さである。
function pairSplitCase(name, sideMs) {
  return named(name, async () => {
    reset({ sideMs });
    pairSplits(60);
    await startPair();
    const ids = [];
    let left = 0;
    for (let i = 0; i < PAIR_ROUNDS; i++) {
      const id = `s${i}`;
      ids.push(id);
      pairAsk(id);
      if ((await waitReply("t1", id, 5000)) === null) return check(`${name}: 結果が返る`, false, `${id} の結果が 5 秒待っても無い`);
      if (!(await waitFor(() => claimKeys("t1").length === 0, 2000))) left++;
      // 探索と待ちの掛け直しのいろいろな段で次の依頼が届くように、間を変える。
      await sleep((i * 37) % 150);
    }
    await sleep(600);
    const counts = ids.map((id) => [splitsFor(id).length, repliesOf(id).length]);
    check(`${name}: どの依頼も pane.split が 1 回、結果が 1 回`, counts.every(([s, r]) => s === 1 && r === 1), JSON.stringify(counts));
    check(`${name}: 終わった後に引き受けの印が残らない`, left === 0 && claimKeys("t1").length === 0, `${left} 回、${JSON.stringify(labelsOf("t1"))}`);
  });
}

// pairResizeCase は、pairSplitCase と同じことを resize で確かめる。1 つの依頼の pane.resize がどれも同じ台からで、狙いの桁になる。
function pairResizeCase(name, sideMs) {
  return named(name, async () => {
    reset({ sizes: {}, sideMs });
    const s = rowScene({ row: ["t2", "t3", "t1"].map((t, i) => ({ id: `p${[2, 3, 1][i]}`, term: t, cols: 90 })) });
    await startPair();
    const terms = ["t2", "t3", "t1"];
    const bad = [];
    for (let i = 0; i < PAIR_ROUNDS; i++) {
      const id = `z${i}`;
      const w = s.widths();
      const want = i % 2 === 0 ? [60, 105, 105] : [90, 90, 90];
      const r = await resizeAsk("t2", id, terms.map((t, j) => ({ terminal: t, cells: want[j], now: w[t] })));
      await waitFor(() => claimKeys("t2").length === 0, 2000);
      await sleep(200 + ((i * 37) % 150));
      const sides = [...new Set(runsOf("pane.resize", r.t0).map((c) => c.side))];
      const got = terms.map((t) => s.widths()[t]);
      const ok = r.t1 !== null && !r.body?.error && sides.length === 1 && repliesOf(id).length === 1 && got.every((c, j) => Math.abs(c - want[j]) <= 1);
      if (!ok) bad.push({ id, sides, replies: repliesOf(id).length, want, got, error: r.body?.error });
    }
    check(`${name}: どの依頼も 1 つの mod だけが境目を動かし、結果が 1 回で、狙いの桁になる`, bad.length === 0, JSON.stringify(bad));
    check(`${name}: 終わった後に引き受けの印が残らない`, claimKeys("t2").length === 0, JSON.stringify(labelsOf("t2")));
  });
}

// 引き受けの印を mod ごとに分けない写しでは、同じ場面で 1 つの依頼を両方が処理する（上の確かめが取り合いの場面を作れていること）。
async function casePairSharedClaimDoubles() {
  await sharedCopy();
  reset({ sideMs: { a: 40, b: 40 } });
  pairSplits(60);
  await startPair("main_shared.js", "main_shared.js");
  let most = 0;
  for (let i = 0; i < 5 && most < 2; i++) {
    pairAsk(`s${i}`);
    await waitReply("t1", `s${i}`, 5000);
    await sleep(500);
    most = Math.max(most, splitsFor(`s${i}`).length);
  }
  check("pair-shared: 印を分けない写しは、1 つの split を両方が処理する", most === 2, `最大 ${most} 回`);
}

// pairYieldCase は、2 つの mod が互いの印を見て両方が降りる場面を作る。最初の引き受けの hc label が、書いてから 60 ms 後のラベルを返すように
// する（両方が書いた後に読む）。lagYield なら、最初の降りる hc label も同じにし、両方が「全員が降りた」と読んで引き受け直す場面にする。
function pairYieldCase(name, lagYield) {
  return named(name, async () => {
    const seen = new Map();
    const once = (key) => {
      const n = seen.get(key) ?? 0;
      seen.set(key, n + 1);
      return n === 0 ? 60 : 0;
    };
    const labelLag = (args, side) => {
      if (args.some((a) => a.startsWith(`${CLAIM}y1.`) && a.endsWith("=1"))) return once(`claim-${side}`);
      if (lagYield && args.length === 3 && args[2].startsWith(`${CLAIM}y1.`)) return once(`yield-${side}`);
      return 0;
    };
    reset({ sideMs: { a: 40, b: 40 }, labelLag });
    pairSplits(60);
    await startPair();
    pairAsk("y1");
    const t1 = await waitReply("t1", "y1", 5000);
    await sleep(600);
    const first = ["a", "b"].map((side) => claimsOf("y1").find((c) => c.side === side));
    check(`${name}: 場面を作る（両方が互いの印を見る）`, first.every((c) => marksIn(c?.after, "y1") === 2), JSON.stringify(first.map((c) => c?.after)));
    const yields = unclaimsOf("y1").slice(0, 2);
    const none = yields.filter((c) => marksIn(c.after, "y1") === 0).length;
    check(`${name}: 場面を作る（降りた後に印を見なかった mod の数）`, yields.length === 2 && none === (lagYield ? 2 : 1), JSON.stringify(yields.map((c) => c.after)));
    check(
      `${name}: どちらか 1 つだけが処理する`,
      t1 !== null && splitsFor("y1").length === 1 && repliesOf("y1").length === 1,
      `結果 ${t1}、pane.split ${splitsFor("y1").length} 回、結果 ${repliesOf("y1").length} 回`,
    );
    const rest = Object.keys(labelsOf("t1"));
    check(`${name}: 依頼と印が残らない`, rest.length === 0, JSON.stringify(rest));
  });
}

// 1 つが処理している最中（pane.split に 700 ms）に降りた mod は、処理中の mod の印を見て、引き受け直さない。
async function casePairYieldWhileServing() {
  reset({ sideMs: { a: 40, b: 80 } });
  pairSplits(700);
  await startPair();
  const t0 = pairAsk("b1");
  const t1 = await waitReply("t1", "b1", 5000);
  await sleep(500);
  const yields = unclaimsOf("b1");
  const reply = repliesOf("b1")[0];
  check("pair-busy: 1 つが処理している間に、もう 1 つが降りる", yields.length === 1 && reply && yields[0].t < reply.t, JSON.stringify(yields));
  check("pair-busy: 降りた mod は、処理中の mod の印を見る", marksIn(yields[0]?.after, "b1") === 1, JSON.stringify(yields[0]?.after));
  const claims = claimsOf("b1").map((c) => c.side).sort();
  check("pair-busy: どちらも引き受けの印を 1 回だけ書く", JSON.stringify(claims) === '["a","b"]', JSON.stringify(claims));
  check("pair-busy: pane.split は 1 回", t1 !== null && splitsFor("b1").length === 1, `${t1 - t0} ms、${splitsFor("b1").length} 回`);
  check("pair-busy: 印が残らない", claimKeys("t1").length === 0, JSON.stringify(labelsOf("t1")));
}

// 引き受け直しが重なり続けても、上限の回数で止まる。どちらも処理せず、自分の印を残さない。依頼は残り、本体が待ちを打ち切って取り下げる。
async function casePairYieldLimit() {
  const labelLag = (args) => (args.some((a) => a.startsWith(`${CLAIM}l1.`)) ? 60 : 0);
  reset({ sideMs: { a: 40, b: 40 }, labelLag });
  pairSplits(60);
  await startPair();
  pairAsk("l1");
  const done = await waitFor(() => unclaimsOf("l1").filter((c) => c.after).length >= PAIR_CLAIMS * 2, 6000);
  await sleep(2500); // 次の定期の探索も、引き受け直さない
  const counts = ["a", "b"].map((side) => claimsOf("l1").filter((c) => c.side === side).length);
  check(`pair-limit: 引き受けの印を書くのは、どちらも ${PAIR_CLAIMS} 回まで`, done && counts.every((n) => n === PAIR_CLAIMS), JSON.stringify(counts));
  check("pair-limit: どちらも処理しない", splitsFor("l1").length === 0 && repliesOf("l1").length === 0, `${splitsFor("l1").length} 回`);
  const keys = Object.keys(labelsOf("t1")).sort();
  check("pair-limit: 依頼と本体が読む印は残り、mod ごとの印は残らない", JSON.stringify(keys) === JSON.stringify([`${CLAIM}l1`, PENDING, `${REQ}l1`]), JSON.stringify(keys));
}

// failOnce は、台 side の、pred に合う最初の hc label だけを「書けたのに誤り」にする labelFail を返す。
function failOnce(side, pred) {
  let done = false;
  return (args, s) => {
    if (done || s !== side || !pred(args)) return false;
    done = true;
    return true;
  };
}

// 2 台目の引き受けの hc label が書けたのに誤りになり、1 台目がその印を見て降りても、2 台目が次の探索で引き受け直して処理する
// （PR #796 のレビューの推奨 1）。vi-imitation.claim.<番号> は後に書いた 1 台目のものなので、自分だけの印が残っていることで拾う。
async function casePairLostClaimReply() {
  const labelFail = failOnce("b", (args) => args.some((a) => a.startsWith(`${CLAIM}e1.`) && a.endsWith("=1")));
  reset({ sideMs: { a: 80, b: 40 }, labelFail });
  pairSplits(60);
  await startPair();
  pairAsk("e1");
  const t1 = await waitReply("t1", "e1", 5000);
  await sleep(600);
  const mine = claimsOf("e1").filter((c) => c.side === "b");
  const first = claimsOf("e1").find((c) => c.side === "a");
  check(
    "pair-lost: 場面を作る（2 台目の応答が失われ、1 台目が 2 台目の印を見て降りる）",
    mine[0]?.failed !== undefined && marksIn(first?.after, "e1") === 2 && unclaimsOf("e1").some((c) => c.side === "a"),
    JSON.stringify([mine[0]?.failed, first?.after]),
  );
  const sides = splitsFor("e1").map((c) => c.side);
  check("pair-lost: 2 台目だけが引き受け直して処理する", t1 !== null && JSON.stringify(sides) === '["b"]' && repliesOf("e1").length === 1, `結果 ${t1}、${JSON.stringify(sides)}`);
  if (mine.length > 1) console.log(`info pair-lost: 誤りから引き受け直しの hc label の始まりまで ${mine[1].start - mine[0].failed} ms（1 往復は 80 ms）`);
  check("pair-lost: 依頼と印が残らない", Object.keys(labelsOf("t1")).length === 0, JSON.stringify(labelsOf("t1")));
}

// 同じく 2 台目の応答が失われても、1 台目が先に印を書いて処理していれば、2 台目は引き受け直しで 1 台目の印を見て降り、処理しない。
async function casePairLostClaimReplyWhileServing() {
  const labelFail = failOnce("b", (args) => args.some((a) => a.startsWith(`${CLAIM}e2.`) && a.endsWith("=1")));
  reset({ sideMs: { a: 40, b: 60 }, labelFail });
  pairSplits(1500);
  await startPair();
  pairAsk("e2");
  const t1 = await waitReply("t1", "e2", 6000);
  await sleep(500);
  const mine = claimsOf("e2").filter((c) => c.side === "b");
  const yields = unclaimsOf("e2").filter((c) => c.side === "b");
  const reply = repliesOf("e2")[0];
  check(
    "pair-lost-busy: 場面を作る（1 台目の処理の間に、2 台目の応答が失われ、引き受け直して降りる）",
    mine.length === 2 && mine[0].failed !== undefined && yields.length === 1 && reply && yields[0].t < reply.t && marksIn(yields[0].after, "e2") === 1,
    JSON.stringify([mine.map((c) => [c.t, c.failed]), yields.map((c) => c.after), reply?.t]),
  );
  const sides = splitsFor("e2").map((c) => c.side);
  check("pair-lost-busy: 1 台目だけが処理する", t1 !== null && JSON.stringify(sides) === '["a"]' && repliesOf("e2").length === 1, JSON.stringify(sides));
  check("pair-lost-busy: 依頼と印が残らない", Object.keys(labelsOf("t1")).length === 0, JSON.stringify(labelsOf("t1")));
}

// 降りる hc label が誤りになった mod は、ほかの mod の様子が分からないので、引き受け直さない（PR #796 のレビューの推奨 3）。
async function casePairYieldFails() {
  const labelFail = failOnce("b", (args) => args.length === 3 && args[2].startsWith(`${CLAIM}g1.`) && args[2].endsWith("="));
  reset({ sideMs: { a: 40, b: 60 }, labelFail });
  pairSplits(1500);
  await startPair();
  pairAsk("g1");
  const t1 = await waitReply("t1", "g1", 6000);
  await sleep(500);
  const yields = unclaimsOf("g1");
  check("pair-yield-fails: 場面を作る（降りる hc label が誤りになる）", yields.length === 1 && yields[0].side === "b" && yields[0].failed !== undefined, JSON.stringify(yields));
  const claims = claimsOf("g1").map((c) => c.side).sort();
  check("pair-yield-fails: 降りた mod は引き受けの印を書き直さない", JSON.stringify(claims) === '["a","b"]', JSON.stringify(claims));
  check("pair-yield-fails: 1 つだけが処理する", t1 !== null && splitsFor("g1").length === 1, `${splitsFor("g1").length} 回`);
}

// 新しい mod が印を書いてから読むまでの間に、mod ごとの印を書かない古い mod が vi-imitation.claim.<番号> を上書きしたら、新しい mod は降り、
// 古い mod だけが処理する（PR #796 のレビューの推奨 3）。
async function casePairOldModOverwrites() {
  await sharedCopy();
  const labelLag = (args, side) => (side === "a" && args.some((a) => a.startsWith(`${CLAIM}o1.`) && a.endsWith("=1")) ? 60 : 0);
  reset({ sideMs: { a: 40, b: 60 }, labelLag });
  pairSplits(60);
  await startPair("main.js", "main_shared.js");
  pairAsk("o1");
  const t1 = await waitReply("t1", "o1", 5000);
  await sleep(600);
  const mine = claimsOf("o1").filter((c) => c.side === "a");
  const own = mine[0]?.args.find((a) => a.startsWith(`${CLAIM}o1=`))?.split("=")[1];
  const seen = mine[0]?.after?.[`${CLAIM}o1`];
  check("pair-old: 場面を作る（新しい mod が、古い mod に上書きされた印を読む）", !!seen && seen !== own && marksIn(mine[0].after, "o1") === 1, JSON.stringify(mine[0]?.after));
  const sides = splitsFor("o1").map((c) => c.side);
  check("pair-old: 古い mod だけが処理し、新しい mod は引き受け直さない", t1 !== null && JSON.stringify(sides) === '["b"]' && mine.length === 1, `${JSON.stringify(sides)}、引き受け ${mine.length} 回`);
  check("pair-old: 印が残らない", claimKeys("t1").length === 0, JSON.stringify(labelsOf("t1")));
}

// withdrawAs は、本体の待ちの打ち切り（internal/mux の withdraw）と同じラベルを消す。依頼、結果、引き受けの印と、mod ごとの印である。
function withdrawAs(term, id) {
  const marks = Object.keys(labelsOf(term)).filter((k) => k.startsWith(`${CLAIM}${id}.`));
  setLabels(term, [`${REQ}${id}=`, `${RES}${id}=`, `${CLAIM}${id}=`, ...marks.map((k) => `${k}=`)]);
}

// 本体が待ちを打ち切った後に、引き受けの印が残らない。打ち切りが引き受けの hc label より先に着く場面と、処理の途中に着く場面を見る。
async function casePairWithdraw() {
  reset({ sideMs: { a: 40, b: 60 } });
  pairSplits(500);
  await startPair();
  pairAsk("w1");
  await waitFor(() => claimsOf("w1").length === 2, 2000); // 引き受けの hc label が着く前
  check("pair-withdraw: 場面を作る（引き受けの印がまだ書かれていない）", claimKeys("t1").length === 0, JSON.stringify(labelsOf("t1")));
  withdrawAs("t1", "w1");
  await sleep(800);
  check("pair-withdraw: 引き受けより先に打ち切ったら割らない", splitsFor("w1").length === 0, `${splitsFor("w1").length} 回`);
  check("pair-withdraw: 引き受けより先に打ち切っても印が残らない", claimKeys("t1").length === 0, JSON.stringify(labelsOf("t1")));

  pairAsk("w2");
  await waitFor(() => splitsFor("w2").length > 0, 3000);
  withdrawAs("t1", "w2");
  await waitFor(() => H.replies.has("w2"), 3000);
  await sleep(500);
  check("pair-withdraw: 処理の途中に打ち切っても、割るのは 1 回で印が残らない", splitsFor("w2").length === 1 && claimKeys("t1").length === 0, JSON.stringify(labelsOf("t1")));
}

// 中央のポップアップは今までどおり、両方の mod が引き受けて、それぞれの画面に窓を出す。mod ごとの印を書かない。
async function casePairPopupUnchanged() {
  reset({ sideMs: { a: 40, b: 40 } });
  await startPair();
  ask("t1", "p1", { op: "popup_show", terminal: "m1/t9" });
  const t1 = await waitReply("t1", "p1", 5000);
  await sleep(500);
  const sides = H.calls.filter((c) => c.args[0] === "openOverlay").map((c) => c.side ?? "a").sort();
  check("pair-popup: 両方の画面に窓が出る", t1 !== null && JSON.stringify(sides) === '["a","b"]', JSON.stringify(sides));
  check("pair-popup: mod ごとの印を書かない", claimsOf("p1").every((c) => c.args.length === 3), JSON.stringify(claimsOf("p1").map((c) => c.args)));
}

// 片方が、印を分けない古い mod でも、結果が返り、印が残らない（二重の処理は残りうる。使い方に、両方に新しい mod を入れると書いた）。
async function casePairMixed() {
  await sharedCopy();
  for (const [fileA, fileB, a, b] of [
    ["main.js", "main_shared.js", 40, 60],
    ["main.js", "main_shared.js", 60, 40],
  ]) {
    reset({ sideMs: { a, b } });
    pairSplits(60);
    await startPair(fileA, fileB);
    pairAsk("m1");
    const t1 = await waitReply("t1", "m1", 5000);
    await sleep(600);
    check(`pair-mixed ${a}/${b}: 結果が返り、印が残らない`, t1 !== null && splitsFor("m1").length >= 1 && claimKeys("t1").length === 0, JSON.stringify(labelsOf("t1")));
  }
}

// mod が 1 つのとき、1 つの依頼の hc の呼び出しの回数と順は、印を分けない写しと同じである。split と resize だけが、引き受けと結果の
// hc label に自分の印を足し、ほかの op と読めない依頼は、引き受けの印だけを書く。
async function caseSingleSameCalls() {
  await sharedCopy();
  const names = {};
  for (const file of ["main_shared.js", "main.js"]) {
    names[file] = {};
    for (const [id, req] of [
      ["s1", { op: "split", direction: "right", argv: ["s1"], focus: false }],
      ["z1", { op: "resize", focus: false, panes: [{ terminal: "t2", cells: 60, now: 90 }, { terminal: "t1", cells: 120, now: 90 }] }],
      ["f1", { op: "focus", terminal: "t2" }],
      ["p1", { op: "popup_show", terminal: "m1/t9" }],
      ["h1", { op: "hello" }],
      ["x1", null],
    ]) {
      reset({ sizes: {}, hcMs: 40 });
      rowScene({ row: [{ id: "p2", term: "t2", cols: 90 }, { id: "p1", term: "t1", cols: 90 }] });
      await start(file);
      const t0 = req ? ask("t1", id, req) : (setLabels("t1", [`${REQ}${id}={`, `${PENDING}=1`]), now());
      const t1 = await waitReply("t1", id, 5000);
      if (t1 === null) return check(`single ${file} ${id}: 結果が返る`, false, "5 秒待っても結果が無い");
      const calls = modCalls(t0, H.replies.get(id));
      const marks = calls.filter((c) => c.args[0] === "label" && c.args.some((a) => String(a).startsWith(`${CLAIM}${id}.`))).length;
      names[file][id] = calls.map((c) => callName(c).split(" ").filter((k) => !k.startsWith(`${CLAIM}${id}.`)).join(" "));
      const want = file === "main.js" && (id === "s1" || id === "z1") ? 2 : 0;
      check(`single ${file} ${id}: mod ごとの印を書く hc label は ${want} 回`, marks === want, JSON.stringify(calls.map(callName)));
      check(`single ${file} ${id}: 印が残らない`, claimKeys("t1").length === 0, JSON.stringify(labelsOf("t1")));
      if (id === "x1") check(`single ${file} x1: 読めない依頼は invalid request`, H.bodies.get(id).error === "invalid request", JSON.stringify(H.bodies.get(id)));
    }
  }
  for (const id of Object.keys(names["main.js"])) {
    const [was, is] = [names["main_shared.js"][id], names["main.js"][id]];
    check(`single ${id}: hc の呼び出しの回数と順が同じ`, was.length > 0 && JSON.stringify(was) === JSON.stringify(is), `${JSON.stringify(was)} と ${JSON.stringify(is)}`);
  }
}

const PAIR_CASES = [
  // hc の 1 往復が、両方 80 ms、両方 160 ms、80 ms と 160 ms、160 ms と 80 ms の場面である。
  pairSplitCase("casePairSplit80", { a: 40, b: 40 }),
  pairSplitCase("casePairSplit160", { a: 120, b: 120 }),
  pairSplitCase("casePairSplit80-160", { a: 40, b: 120 }),
  pairSplitCase("casePairSplit160-80", { a: 120, b: 40 }),
  pairResizeCase("casePairResize80", { a: 40, b: 40 }),
  pairResizeCase("casePairResize80-160", { a: 40, b: 120 }),
  casePairSharedClaimDoubles,
  pairYieldCase("casePairYieldBoth", false),
  pairYieldCase("casePairYieldBothTwice", true),
  casePairYieldWhileServing,
  casePairYieldLimit,
  casePairLostClaimReply,
  casePairLostClaimReplyWhileServing,
  casePairYieldFails,
  casePairOldModOverwrites,
  casePairWithdraw,
  casePairPopupUnchanged,
  casePairMixed,
  caseSingleSameCalls,
];

const CASES = [
  ...PAIR_CASES,
  ...RESIZE_CASES,
  ...RESTORE_CASES,
  dragCloseCase("caseRestoreDragMidClose", ["p1", "left", 20]),
  dragCloseCase("caseRestoreDragLeftClose", ["ver", "left", 10]),
  quickCyclesCase("caseRestoreQuickToTree", 1),
  quickCyclesCase("caseRestoreQuickShared", 0.6),
  caseRestoreOvershoot,
  shrinkCase("caseRestoreShrinkShared85", 0.6, 0.85),
  shrinkCase("caseRestoreShrinkToFile85", 0, 0.85),
  shrinkCase("caseRestoreShrinkToFile95", 0, 0.95),
  shrinkCase("caseRestoreShrinkShared95", 0.6, 0.95),
  userClosedCase("caseRestoreUserClosed", false),
  userClosedCase("caseRestoreStaleFrom", true),
  caseRestoreLateClose,
  caseRestoreRatio,
  caseRestoreStillOpen,
  caseRestoreOldMod,
  named("caseSplitSizeBorn200", () => bornCase(200, 120)),
  named("caseSplitSizeBorn80", () => bornCase(80, 24)),
  caseSplitSizeBornStuck,
  caseSplitSizeRight,
  caseSplitSizeLeft,
  caseSplitKeep,
  caseSplitFocusLag,
  caseSplitFocusNever,
  caseSplitSizeDown,
  ...CELLS_CASES,
  caseSplitNoSize,
  caseSplitSizeResizeError,
  caseSplitSizeWrongWay,
  caseSplitSizeNoSrc,
  caseNoScanWhileWoken,
  caseNoScanWhileWokenFirstScan,
  caseNextRequestWhileServing,
  caseRemarkForOthers,
  caseTraceContext,
  caseScanFallback,
  caseScanNotStarved,
  caseServeRoundsLimit,
  casePopupShow,
  casePopupShowGone,
  caseBandBlank,
  casePopupShowPaths,
  casePopupShowOldMod,
  caseClaimNotBehindScan,
  caseIdleWhileEvents,
  caseTraceFlushNotWaited,
  caseTraceSlowHc,
  casePopupShowScanRace,
  caseLateWakeWhileScanClaims,
  caseForcedScanSkipsServing,
  caseDiag,
  caseDiagThrows,
  caseDiagLabelTooLong,
  caseSizeEstimate,
  caseSizeImplausible,
  caseSizeScreenShrunk,
  caseSizeCellChanges,
  caseSizeRemembered,
  caseSizeTruncated,
  caseSizeNarrowed,
  caseSizeFit,
  caseRefreshNotBlocking,
  ...PAD_VARIANTS.map((v, i) => Object.defineProperty(() => casePadVariants([v]), "name", { value: `casePadVariants-${i}` })),
  caseSizeUnstable,
  casePosCentered,
  casePosEstimateAndProbe,
  casePosFallback,
  casePosDiagCut,
  casePosStale,
  casePosLayoutParts,
  casePosClampRight,
  casePosSplitMemory,
  named("caseClaimAfterResult80", () => claimAfterResultCase(80)),
  named("caseClaimAfterResult160", () => claimAfterResultCase(160)),
  ...SHAPES.flatMap(([name, opts]) => [0, 30, 60, 150].map((gap) => named(`caseClaimShape-${name}-${gap}`, () => claimShapeCase(name, opts, gap)))),
  caseSnapshotStaleNoLoop,
  caseTabHide,
  caseTabHiddenEnds,
  caseTabRepeat,
  caseTabSplit,
  caseTabTwoPopups,
  caseTabFromTab,
  caseTabStaleBandClose,
  caseTabHiddenIdle,
  caseTabBeforeReady,
  caseClaimOnlyLeft,
  caseStuckRunOthersServed,
  caseClearPendingRace,
  // 上限は、手元で直した版が 1、3、1、1 個、直す前の main.js が 7、12、1、3 個だった（3 回とも同じ）。
  // 上限（t2 を書いてから t2 の結果までの t1 の結果の数）は、手元で直した版の最大に 1 を足した値にした。off ごとに、直した版は
  // ラベル付き 150 ms で 1、2、2 個、ラベル無し 150 ms で 3、3、2 個、ラベル付き 300 ms で 1、1、1 個、ラベル無し 300 ms で 1、0、0 個、
  // 直す前の main.js（7c34aff）は 7、7、5 個、12、12、10 個、1、1、1 個、3、2、5 個だった（ラベル付き 300 ms は後退を見るだけ）。
  ...[
    ["labels", 150, 3],
    ["nolabels", 150, 4],
    ["labels", 300, 2],
    ["nolabels", 300, 2],
  ].flatMap(([shape, iv, limit]) =>
    [60, iv + 60, iv * 3 + 60].map((off) => named(`caseStarveFast-${shape}-${iv}-${off}`, () => starveFastCase(shape, iv, off, limit))),
  ),
];

// named は、名前 name の確かめ fn を作る（場面を引数で渡す確かめを CASES に置くため。無名の関数は名前が空になる）。
function named(name, fn) {
  return Object.defineProperty(fn, "name", { value: name });
}

// 3 つ目からの引数: --list なら確かめの名前を 1 行に 1 つ出して終わる。--case <名前> なら、その名前の確かめだけを流す。
// どちらも無ければ、すべてを順に流す。環境変数 MOD_TEST_ONLY があれば、名前にその文字列を含む確かめだけを流す（手元で一部を流し直すため。
// --case のときは見ない）。
// 名前が空か、英数字と _ と - 以外を含むか、重なっていれば、確かめを流さずに 2 で終わる（PR #482 のレビューの推奨 2。
// 無名の関数を CASES に置くと、その確かめが Go のサブテストにならずに抜ける）。
const rest = process.argv.slice(4);
const bad = CASES.map((c) => c.name).filter((n, i, all) => !/^[A-Za-z0-9_-]+$/.test(n) || all.indexOf(n) !== i);
if (bad.length > 0) {
  console.error(`invalid or duplicate case names: ${JSON.stringify(bad)}`);
  process.exit(2);
}
if (rest[0] === "--list") {
  for (const c of CASES) console.log(c.name);
  process.exit(0);
}
const only = rest[0] === "--case" ? rest[1] : null;
if (only !== null && !CASES.some((c) => c.name === only)) {
  console.error(`no case ${only}`);
  process.exit(2);
}

await setup();
let ran = 0;
for (const c of CASES) {
  if (only !== null && c.name !== only) continue;
  if (only === null && process.env.MOD_TEST_ONLY && !c.name.includes(process.env.MOD_TEST_ONLY)) continue;
  const before = checks;
  try {
    await c();
  } catch (e) {
    check(c.name, false, e?.stack ?? String(e));
  }
  // 確かめを 1 つも見なかった確かめは、流れなかったものとして落とす。
  if (checks === before) check(`${c.name}: 確かめを 1 つ以上見る`, false, "check を呼ばずに終わった");
  ran++;
}
reset();
H.alive = false;
if (ran === 0) {
  console.log("確かめを 1 つも流さなかった");
  process.exit(1);
}
if (failures.length > 0) {
  console.log(`${failures.length} 件の確かめが失敗した`);
  process.exit(1);
}
process.exit(0);
