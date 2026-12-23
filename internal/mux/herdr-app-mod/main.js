// vi-imitation の herdr app の mod（#440）。
//
// herdr app の中で動く vi-imitation は、herdr app の命令（pane.split など）を直接呼べない。
// vi-imitation は、ペインを割る依頼を、元の端末の hc のラベルとして書く（internal/mux の HerdrApp）。
// この mod は、依頼のある端末を、別のマシンでは hc events の知らせで、ほかに 2 秒ごとの探索で見つけ（知らせで待てないマシンに依頼のあった後の 30 秒と、
// 窓が開いている間は 0.5 秒ごと）、herdr app の命令でペインを割り、結果を同じ端末のラベルに書き返す。
//
// ラベル（値は JSON。internal/mux/herdrapp.go と合わせる）:
//   vi-imitation.pending=1        依頼のある端末の印。hc ls --label で探す（hc ls はラベルを返さない）
//   vi-imitation.req.<番号>       依頼 {id, op, direction, argv, cwd, width, height, size, focus, terminal, keep, restore}
//   vi-imitation.res.<番号>       結果 {id, error, terminal, focus_error, focused, busy, ops, diag}
//   vi-imitation.claim.<番号>     この mod の写しが依頼を引き受けた印（同じ依頼を 2 つの写しが処理しないため）。値は最後に書いた写しの nonce
//   vi-imitation.claim.<番号>.<nonce>=1
//                                 split と resize の依頼を、写し <nonce> が引き受けようとしているか処理している印（#793。claim）。
//                                 写しごとに名前が違うので、2 台の PC の mod がほぼ同時に書いても上書きし合わない
//   vi-imitation.split=<番号>     split で開いた新しい端末に、その中で動く本体の包んだスクリプトが付ける印。
//                                 run("pane.split") が番地を返さないときに、新しい端末を探すのに使う（#444）
//   vi-imitation.popup=<番号>     popup で起動した窓の端末と、popup_show で窓に出した端末に付ける印。
//                                 この印の端末が無くなったら（中のコマンドが終わった）窓を閉じる（#452）
//
// 依頼の op:
//   split        元の端末のペインを direction（right、down、left）に割り、新しいペインで argv を起動する。
//                left は右に割ってから pane.swap で元のペインと入れ替える。focus が false なら元のペインへフォーカスを戻す
//                （keep があれば、元のペインでなく keep の端末のペインへ戻す。本体が、カーソルのあるペインと別のペインを割らせたとき。#584）
//                size（元のペインに対する新しいペインの大きさの百分率）があれば、割った後に pane.resize で境目を動かして合わせる
//                （fitSplit。#570）。合わせられなくても、割ったペインを使う。合わせ方の材料と結果を、結果の diag と記録の diag の行に書く
//                left で restore（{new, from, gone, others}。前に同じペインの左に開いた見比べの版のペインが閉じる直前の、版とこのペインと
//                ほかのペインの桁）が
//                あれば、size より先に、割った後の新しいペインと元のペインの桁をその桁に合わせる（fitRestore。#735）。gone の端末を出す
//                ペインがまだあれば、閉じ切るのを待ってから割る
//   focus        terminal の端末のペインへフォーカスを移す
//   focused      terminal の端末のペインにフォーカスがあるかを答える
//   popup        argv を、herdr.* のラベルの無い端末として hc run で cwd に起動し、その端末を画面の中央の窓（openOverlay の kind window）に出して、
//                キーボードをその端末へ移す。窓の大きさは、width と height の百分率を、見積もった画面の大きさに当てて決める（popupSize。#473）。
//                見積もれないときは POPUP_SIZE にする。窓を出すたびに大きさの材料を集め（popupDiag）、結果の diag に書く
//                窓は、レイアウトの端末の領域（アクティブなタブを描くブロック）の中央に置く（popupPos。#477）。置き場所を決められなければ、
//                at を渡さず、herdr app の窓全体の中央に出す
//                この herdr app に窓が既に開いていれば、開かずに busy を返す（#452）。窓の上には、この mod の写し（props の popup）を
//                帯として置く。帯はドラッグの取っ手と閉じるボタンで、窓が mod の外で消えたら（レイアウトを替えたなど）close で端末を終わらせる
//                窓を開いたタブから別のタブへ移ったら窓だけを閉じて隠し、端末は残す。元のタブへ戻ったら、同じ端末を同じ大きさと位置の窓に
//                出し直す（followTabs。#498）。隠している窓は busy に数えない（別のタブからは窓を開ける）
//   popup_show   本体が前もって hc run で起動した、画面に出していない端末 terminal（中で部品の client が待っている）を、popup と同じ窓に出す。
//                hc run を待たないので、popup より早く中身が出る（#459）。窓が既に開いていれば busy を返す
//   popup_close  依頼を書いた端末から開いた窓の端末を終わらせ、窓を閉じる
//   hello        この mod の知っている op を ops で答える。本体は、popup を知っているかをこれで確かめ、知らなければ（古い mod）
//                ポップアップを vi-imitation の画面の中に描く
//   resize       panes（[{terminal, cells, now}]。左から右へ隣り合って並ぶ端末と、本体が決めた狙いの桁と、本体が読んだ今の桁）の各端末の
//                ペインの幅を、並びの中の境目を pane.resize で動かして狙いの桁にし、動かした後の各端末の桁を cells で返す（resizePanes。#736）。
//                端末が隣り合っていないと分かったら、layout を真にして誤りを返す
//
// herdr app が別のマシンの端末を扱うときは、hc をそのマシンで動かし（exec の on）、app の命令には machine/t7 の形の番地を渡す。
// ラベルに書く番地は、そのマシンの番地（machine/ の前置きなし）にする。

import { View, div } from "gpui-kit";
import { h_flex } from "gpui-base";
import {
  checking,
  closeOverlay,
  exec,
  focused,
  layout,
  machines,
  openOverlay,
  panes,
  props,
  run,
  settings,
  theme,
  window as appWindow,
} from "herdr";
// spaces() は、窓を開いたタブが閉じられたかを見るため（tabGone。#498）にだけ使う。名前で import すると、herdr app が spaces を
// 持たなかったときに mod の読み込みごと失敗するので、名前空間から読む（無ければ使わない）。
import * as herdrApi from "herdr";

const PENDING = "vi-imitation.pending";
const REQ = "vi-imitation.req.";
const RES = "vi-imitation.res.";
const CLAIM = "vi-imitation.claim.";
// EXCLUSIVE は、同じマシンにつないだすべての herdr app の mod のうち、1 つだけが処理する op である（#793。FR-473。claim）。
// この 2 つは、すべての画面が共有するペインの配置を変えるので、2 回行うと壊れる。窓（popup、popup_show、popup_close）とフォーカスは
// 画面ごとのもので、1 つだけが処理すると、使っていない PC の画面にだけ窓が出ることがあるので、入れない。
const EXCLUSIVE = new Set(["split", "resize"]);
// CLAIM_ROUNDS は、EXCLUSIVE の依頼 1 つに、1 つの mod が続けて引き受けの印を書く回数の上限である（claim。仮の値）。引き受け直すのは、
// 互いの印を見て全員が降りたときだけで、herdr-core v0.1.22 では起きない見込みである（claim）。hc の実装が変わったときの備えとして置く。
const CLAIM_ROUNDS = 5;
// SPLIT は、新しい端末で動く本体の包んだスクリプトが自分に付けるラベルの名前である（値は依頼の番号。internal/mux の HerdrAppSplitLabel）。
const SPLIT = "vi-imitation.split";
// pane.split の後に、SPLIT のラベルの付いた端末とそのペインを探す上限。探しても見つからなかった依頼の端末は、ORPHAN_MS の間、
// 現れたら hc kill で閉じる。
const FIND_MS = 5000;
const ORPHAN_MS = 60000;
// FOCUS_WAIT_MS と FOCUS_POLLS は、paneOf が pane.focus {terminal} の後に、focused() がその端末へ移るのを読み直して待つ長さと回数の上限である（#589）。
// 2026-12-09 のオーナーの記録では、pane.focus の直後の focused() はまだ前の端末を返し、67 ms 後の記録では移っていた。上限は、それに
// 余裕を持たせた仮の値である。FOCUS_PAUSE_S は、読み直す間に挟む sleep の秒である。
const FOCUS_WAIT_MS = 300;
const FOCUS_POLLS = 6;
const FOCUS_PAUSE_S = "0.05";
// FIT_WAIT_MS と FIT_POLLS は、割った後と pane.resize の後に、新しい端末の桁（行）が変わるのを hc get で待つ長さと回数の上限である（fitSplit。#570）。
// 端末の桁と行が herdr app のペインの大きさに追いつくまでの長さは確かめていない（仮）。FIT_PAUSE_S は、読み直す間に挟む sleep の秒である。
const FIT_WAIT_MS = 1500;
const FIT_POLLS = 20;
const FIT_PAUSE_S = "0.05";
// FIT_HALF_SLACK は、割った直後の新しい端末の桁（行）を、半分の見込みからこれだけ外れても合わせ終わった値と見る差である（splitHalf）。
const FIT_HALF_SLACK = 2;
// FIT_TOL_CELLS は、新しいペインの桁（行）が狙いとこれだけしか違わなければ、境目を動かさない差である（fitSplit）。
const FIT_TOL_CELLS = 1;
// FIT_LEARN_MIN は、pane.resize で動いた桁（行）から 1 桁（1 行）の画素を覚えるのに要る、動いた数の下限である（少ないと切り捨ての分でぶれる）。
const FIT_LEARN_MIN = 4;
// FIT_CELL は、1 桁の幅と 1 行の高さ（px）の仮の値である（fitSplit の最初の pane.resize。窓の測り（cell）も、前の pane.resize の
// 測り（splitCell）も、settings() の font_size も無いとき）。最初の pane.resize で動いた桁から測り直して、もう 1 回だけ合わせ直す。
const FIT_CELL = { w: 8, h: 18 };
// FIT_BORDER_MOVES は、fitBorder が 1 つの境目を動かす回数の上限である（1 回目の動いた桁から 1 桁の px を測り直し、2 回目で合わせ、
// 境目の位置の端数で 1 桁ずれたら 3 回目で直す）。
const FIT_BORDER_MOVES = 3;
// FIT_CAUTION は、fitBorder の cautious で、1 回目に見込みの何倍だけ動かすかである（仮）。戻せない向きの境目（restore の左の境目）を、
// 1 桁の px の見込みが大きすぎるときに動かしすぎないためである（足りない分は 2 回目に測った 1 桁で動かす）。
const FIT_CAUTION = 0.8;
// RESTORE_GONE_MS と RESTORE_GONE_POLLS は、restore の gone（前に開いた版の端末）を出すペインが無くなるのを待つ長さと回数の上限である
// （waitGone。#735）。本体の tmux の層の閉じかけの待ち（internal/mux の leftCloseWait）と同じ 500 ms にした（仮）。
const RESTORE_GONE_MS = 500;
const RESTORE_GONE_POLLS = 10;
// RESTORE_SLACK は、restore で、ペインが受け取った桁の和を閉じた版の幅（版の桁と境目の分）と比べるときと、足りない分 g を 0 とみるときの
// 余裕の桁である（fitRestore。桁の切り捨ての分）。
const RESTORE_SLACK = 2;
// splitCell は、pane.resize の px と、それで動いた新しいペインの桁と行から測った、1 桁の幅と 1 行の高さ（px）である（fitSplit）。
// 測るまでは null である。この mod が読み込まれている間だけ覚え、写しの間で共有する。
const splitCell = { w: null, h: null };
// 探す間隔。hc events の知らせで待てないマシン（待ちが失敗した、退いている、このコンピューター）に依頼があってから IDLE_AFTER_MS の間と、
// 窓が開いている間は POLL_MS ごとに、それ以外は IDLE_POLL_MS ごとに探す（shortPoll）。知らせで待てるマシンの探索は取りこぼしの拾い直しなので、
// 依頼の後も間隔を縮めない（#469。2026-11-30 のオーナーの記録で、500 ms ごとの探索が時間の多くを占め、知らせの依頼と重なっていた）。
// 本体は依頼を書いてから 10 秒（internal/mux の HerdrAppWait）待つので、静かな間の 2 秒は待ちに収まる。
// 別のマシンへの exec は SSH を通るので、依頼の無い間は探す回数を減らす（AGENTS.md の「poll gently」）。
const POLL_MS = 500;
const IDLE_POLL_MS = 2000;
const IDLE_AFTER_MS = 30000;
// hc を動かせなかったマシン（hc が無い、繋がらない）は、FAIL_BACKOFF_MS の間は探さない。
const FAIL_BACKOFF_MS = 30000;
const HC_TIMEOUT_MS = 10000;
// HC_SLOW_MS は、hc の 1 回の呼び出しを遅いと見て、記録の行に slow の印と、そのときの様子（slowInfo）を足す長さである（#585）。
// 2026-12-09 のオーナーの記録では、いつもの hc の 1 回は 70〜150 ms で、遅れた間は 1,079〜3,698 ms だった。
const HC_SLOW_MS = 1000;
// hcRunning は、返っていない hcRun の数である（#585。遅い行に、そのとき mod が並べていた hc の数を残す）。
let hcRunning = 0;
// TICK_MS は、探すかを決めるタイマーの刻みである。起こされたら（wakeLoop）、この刻みのうちに探す。
const TICK_MS = 50;
// WAKE_SCRIPT は、別のマシンで、ラベル $1 の付いた端末の変化を hc events で待つ sh のスクリプトである。
// hc events は最初に今の様子を 1 行で出し、変化のたびに 1 行を足す（2026-11-27 にこのホストの hc で、ラベルを付けてから 5 ms で 2 行目が出た）。
// 2 行目が出たら 1 とその 2 行目（変化の知らせ。type が labels なら、data.labels に変わった後のラベル）、WAKE_WAIT_S 秒経っても出なければ 0、
// hc events が終わったら（使えない）2 を出して終わる。
// timeout と mkfifo があれば、hc events の出力を名前付きパイプから read で読み、2 行目が出たらすぐ終わる（#465。今までは一時ファイルの行数を
// 50 ms ごとに数えていた）。パイプの先で head を使うと、hc events が次に書くまで sh が終わらないので、名前付きパイプにして、読み終えたら
// trap で hc events を止める。どちらかが無ければ、今までどおり一時ファイルの行数を数える。
// sh が外から終わらされても（herdr app を閉じた、SSH が切れた、exec の取り消し。HUP、TERM、INT）、hc events と一時ファイルを残さない
// （PR #453 の再レビューの必須 1）。trap の EXIT で片付け、シグナルでは exit して EXIT の片付けを走らせる。
// sh が KILL で終わったときに備えて、timeout があれば hc events を WAKE_WAIT_S 秒と少しで終わらせる。
//
// $2 が 2 なら、先回りの待ち（#476。wakeLoop が、知らせで依頼を処理し始めるときに、次の待ちとして先に始めるもの）として動く。
// 結果を書いてから待ちを掛け直すまでに書かれた依頼は変化の行に出ないので、処理の間に次の待ちを始めておき、結果の後の依頼を変化の行で
// 受ける（偽の hc の 80〜160 ms で、結果の 0〜30 ms 後の依頼の引き受けが、処理の後の探索の hc ls と hc get を待って 270〜470 ms 遅れていた）。
// 先回りの待ちは、自分の引き受けと結果の hc label の変化で戻らないように、引き受けられていない依頼を持つ変化の行（依頼のラベル
// vi-imitation.req.<番号> があり、同じ番号の引き受けの印 vi-imitation.claim.<番号> が無い依頼を持つ行）だけで戻る。
// 変化の行がラベル（"labels":）を持たない形なら、どの行でも戻る（今までの待ちと同じ）。
// 最初の行（今の様子）は、次の 3 つに分ける（hc events --label の最初の行の形は確かめていないため。PR #484 のレビューの必須 1）。
//   - "terminals":[]: 端末が無い。変化の行を待つ
//   - "terminals": と "labels": を持つ: 引き受けられていない依頼を持てば 3 とその行を出して終わる（先回りの待ちが今の様子を出す前に結果が
//     書かれた場合）。持たなければ変化の行を待つ
//   - それ以外（ラベルが無い、形が違う）: 4 を出してすぐ終わる。wakeLoop は今までどおり処理の後に探索を起こし、そのマシンでは先回りをやめる
// 先回りの待ちでは、最後の行に最初の行を出す（mod の記録に形の要約を書くため）。
const WAKE_WAIT_S = 25;
// WAKE_FRESH は、行 $1 が、ラベルを持たないか、引き受けられていない依頼を持つかを返す sh の関数である（WAKE_SCRIPT の先回りの待ち）。
const WAKE_FRESH =
  // 依頼ごとに、その番号の引き受けの印が無いかを見る（依頼の数と印の数で比べると、依頼の無い印だけが残った端末で、その後の依頼を
  // すべて読み流した。PR #484 の再レビューの必須 1）。処理している依頼（スクリプトの $3 の空白区切りの番号。own に写す）は数えない
  // （結果を書く前の今の様子に、自分の依頼が引き受けられていない依頼として出るため）。
  `fresh() { case "$1" in *'"labels":'*) ;; *) return 0;; esac; x=$1; q='"vi-imitation.req.'; ` +
  `while :; do case "$x" in *"$q"*) ;; *) return 1;; esac; x=\${x#*"$q"}; id=\${x%%'"'*}; ` +
  `case " $own " in *" $id "*) continue;; esac; case "$1" in *"\\"vi-imitation.claim.$id\\""*) ;; *) return 0;; esac; done; }; ` +
  `shape() { case "$1" in *'"terminals":[]'*|*'"terminals": []'*) k=e;; *'"terminals":'*'"labels":'*) k=l;; *) k=u;; esac; }; `;
const WAKE_SCRIPT =
  // 一時ディレクトリの名前は、KILL で残ったときに何が作ったかが分かるように vi-imitation- で始める（PR #453 の再レビューの推奨 3）。
  `umask 077; p=; d=$(mktemp -d "\${TMPDIR:-/tmp}/vi-imitation-herdr-app-wake.XXXXXX") || exit 1; f="$d/e"; ` +
  `trap 'if [ -n "$p" ]; then kill "$p" 2>/dev/null; fi; rm -rf "$d"' EXIT; trap 'exit 1' HUP TERM INT; ` +
  WAKE_FRESH +
  `own="$3"; ` +
  `if command -v timeout >/dev/null 2>&1 && mkfifo "$f" 2>/dev/null; then ` +
  `timeout ${WAKE_WAIT_S} hc events --json --label "$1" > "$f" 2>/dev/null & p=$!; exec 3< "$f"; ` +
  `IFS= read -r a <&3 || { echo 2; exit 0; }; ` +
  `if [ "$2" = 2 ]; then shape "$a"; ` +
  `if [ "$k" = u ]; then echo 4; echo; printf '%s\\n' "$a"; exit 0; fi; ` +
  `if [ "$k" = l ] && fresh "$a"; then echo 3; printf '%s\\n' "$a" "$a"; exit 0; fi; ` +
  `while IFS= read -r b <&3; do if fresh "$b"; then echo 1; printf '%s\\n' "$b" "$a"; exit 0; fi; done; ` +
  `elif IFS= read -r b <&3; then echo 1; printf '%s\\n' "$b"; exit 0; fi; ` +
  `wait "$p"; s=$?; p=; if [ "$s" = 124 ]; then echo 0; else echo 2; fi; exit 0; fi; ` +
  `t=; if command -v timeout >/dev/null 2>&1; then t="timeout ${WAKE_WAIT_S + 5}"; fi; ` +
  `$t hc events --json --label "$1" > "$f" 2>/dev/null & p=$!; r=0; i=0; j=2; k=; a=; b=; ` +
  `while [ "$i" -lt ${WAKE_WAIT_S * 20} ]; do l=$(wc -l < "$f"); ` +
  `if [ "$2" != 2 ]; then [ "$l" -ge 2 ] && { r=1; b=$(sed -n 2p "$f"); break; }; ` +
  `else if [ -z "$k" ] && [ "$l" -ge 1 ]; then a=$(sed -n 1p "$f"); shape "$a"; ` +
  `if [ "$k" = u ]; then r=4; break; fi; if [ "$k" = l ] && fresh "$a"; then r=3; b=$a; break; fi; fi; ` +
  `while [ -n "$k" ] && [ "$j" -le "$l" ]; do b=$(sed -n "\${j}p" "$f"); j=$((j+1)); if fresh "$b"; then r=1; break 2; fi; done; fi; ` +
  `kill -0 "$p" 2>/dev/null || { r=2; break; }; sleep 0.05; i=$((i+1)); done; ` +
  `echo "$r"; if [ "$r" = 1 ] || [ "$r" = 3 ] || [ "$r" = 4 ]; then printf '%s\\n' "$b"; if [ "$2" = 2 ]; then printf '%s\\n' "$a"; fi; fi`;
const WAKE_TIMEOUT_MS = (WAKE_WAIT_S + 15) * 1000;
// WAKE_QUICK_MS より短い待ちが WAKE_QUICK_MAX 回を超えて続いたら、待つのをやめて退く。
const WAKE_QUICK_MS = 200;
const WAKE_QUICK_MAX = 20;

// POPUP は、popup で起動した窓の端末に付けるラベルの名前である（値は依頼の番号。internal/mux の HerdrAppPopupLabel）。
const POPUP = "vi-imitation.popup";
// OPS は、hello で答える、この mod の知っている op である。
const OPS = ["split", "focus", "focused", "popup", "popup_show", "popup_close", "hello", "resize"];
// POPUP_SIZE は、窓の大きさの下限で、画面の大きさを見積もれないときの大きさである（論理ピクセル。popupSize）。
// #452 から PR #474 までは、いつもこの大きさだった（2026-11-30 のオーナーの記録で、全画面でも割ったときでも窓の端末は 116 × 30 で、
// 中身が収まっていた）。window() は大きさを返さない（同じ記録で、項目は platform、titlebar、buttons、maximized、fullscreen、active、
// visible だけだった）ので、大きさに使わない。
const POPUP_SIZE = { width: 960, height: 600 };
// SCREEN_FIT は、窓の大きさの上限を、見積もった画面の大きさの何倍にするかである（popupSize）。1 桁と 1 行の画素の見積もりが大きすぎる分
// （窓の中の余白を桁に割り振った分など）を吸う。
const SCREEN_FIT = 0.95;
// FIT_TOL と CELL_TOL は、窓を出した後の窓の端末の桁（行）を、覚えた式（learnCell の「画素 = 余り + 桁 × 1 桁」）で予想した桁（行）と
// 比べる境目（比）である。FIT_TOL に収まれば覚えた式を保ち、外れれば 2 つの測りから式を求め直す。求め直せず、CELL_TOL も外れれば
// 測り直す（probe）。偽の herdr の余白 32 px では、仮の余りの式で 960 px と 1772 px の窓の予想のずれは約 1.3%。
const FIT_TOL = 1.03;
const CELL_TOL = 1.08;
// FIT_MAX は、2 つの測りから式を求めるのを、予想とのずれ（比）がこれ以下のときに限る境目である。余りが PAD_MAX までなら、横 2000 px、
// 縦 1300 px ほどまでの窓で、仮の余りの式との比はこれに収まる。これを超えるずれ（文字を 8 px から 6 px にした、窓が大きく切り詰められた）は、
// 式を求め直さずに測り直す（求め直すと、文字の大きさが変わる前の測りと後の測りを混ぜた式になる）。
const FIT_MAX = 1.25;
// FIT_MIN は、2 つの測りから式を求めるのに要る、桁（行）の差の下限である（差が小さいと、桁の切り捨ての分で 1 桁の画素がぶれる）。
const FIT_MIN = 8;
// PAD_MAX は、2 つの測りから求めた余り（窓の画素のうち端末の桁と行に使われない分。縦は帯を含む）として、ありうると見る上限（論理ピクセル）である。
const PAD_MAX = 200;
// PROBE_MAX は、見積もりで開いた窓で測り直しを決めた（shrunk か truncated）回数が、間に予想どおりの窓（kept）を挟まずに続いたときの上限である。
// 達したら、それ以上は測り直さずに POPUP_SIZE で開き続ける（why "unstable"。どんな余りでも、大きい窓と小さい窓を交互に出し続けない最後の守り）。
const PROBE_MAX = 2;
// SPLIT_SLACK は、2 つに割ったタブの 2 つのペインの桁（行）の和を、覚えた画面の桁（行）と同じと見る差である（screenCells）。
// 割ると、ペインの境目の分だけ和が画面より少し小さくなる（2026-11-30 の記録で、全画面 238 桁、左右に割ると 116 桁が 2 つ）。
const SPLIT_SLACK = 8;
// REFRESH_MAX は、窓を出した後に桁と行を取り直す、元の端末と同じタブの端末の数の上限である（refreshTab）。
const REFRESH_MAX = 3;
// CELL_W と CELL_H と CELL_RATIO は、1 桁の幅と 1 行の高さ（論理ピクセル）と、高さと幅の比として、ありうると見る範囲である（learnCell）。
// 外れる見本（窓に合わせる前の端末の桁と行。待たせた端末は 200 × 120 で起動する）からは覚えない。
const CELL_W = [4, 40];
const CELL_H = [8, 80];
const CELL_RATIO = [1.2, 4];
// DIAG_MAX は、窓の大きさの材料（popupDiag）の 1 つの値を、JSON で何文字までにするかである（結果のラベルを長くしすぎない）。
const DIAG_MAX = 400;
// DIAG_TOTAL は、材料の全体を JSON で何文字までにするかである（仮。超えたら主な項目だけにする。finishDiag）。
// 1 つの値を DIAG_MAX で切っても、切った文字列が結果の JSON で "\"" などに広がるので、全体にも上限を置く（PR #474 の再レビューの推奨 1）。
const DIAG_TOTAL = 1500;
// DIAG_CUT は、材料の全体が DIAG_TOTAL を超えたときに、先に外す項目である（finishDiag）。panes と focused の形は、2026-11-30 と
// 2026-12-01 のオーナーの記録で分かったので、窓の置き場所の材料（pos と tree。#477）より先に外す。
const DIAG_CUT = ["panes", "focused", "tree"];
// SIZES_MAX は、覚える端末の桁と行（termSizes）の数の上限である。超えたら忘れてやり直す。
const SIZES_MAX = 200;
// MOD は、この mod のフォルダーの名前である（使い方の mods/vi-imitation/）。窓の上の帯に、この mod の写しを props で置く。
const MOD = "vi-imitation";
// TITLE_PX は、窓の上の帯（ドラッグと閉じるボタン）の高さ（論理ピクセル）である。
const TITLE_PX = 26;
// TREE_DEPTH と TREE_NODES は、layout() の木をたどる深さと節の数の上限である（popupPos。形の違う値や大きすぎる木で止まらないため）。
const TREE_DEPTH = 16;
const TREE_NODES = 400;
// EST_SLACK は、見積もった画面（areaEstimate）が今の端末の領域より大きすぎうる割合である（仮。popupPos の "est-margin"）。
// 2026-11-30 の記録の窓 960 × 600 と 116 × 30 では、1 桁の見積もりの大きすぎる分は約 3% だった（popupSize の注記）。
const EST_SLACK = 1.05;
// bandPx は、レイアウトに置かれたこの mod の帯（窓の上の帯でない写し）の根の要素の大きさ { w, h } である（on_size_change の値。
// AGENTS.md では window px で、settings().zoom で割るとレイアウトの px になる）。帯が描かれる前は null である（popupPos。#477）。
// 写しの間で共有し、最後に知らされた値を持つ。
let bandPx = null;

// popups は、この herdr app に開いている（開いている途中と、隠している間を含む）窓である。{ on, from, id, terminal, overlay, tab, ready } と、
// 窓を出し直すための { spec, gen, hidden, hiddenAt, reshowing, focusAt } を持つ（#498。followTabs）。
// 写しの間で共有し、1 つの herdr app に見えている窓（隠していない窓）を 1 つだけ開く（どのタブの vi-imitation からの依頼でも同じ。使い方に書いた）。
const popups = new Set();
// windowGen は、窓を開くたびに増やす番号である。窓の上の帯の props の gen に書き、席の gen と比べて、隠すために閉じた窓や、出し直す前の
// 窓の帯の close を、利用者が閉じた窓と読み違えない（endPopup。#498）。
let windowGen = 0;
// watching は、ある写しが窓の端末の終わりを確かめている途中であることを表す（写しが重ねて閉じない）。
let watching = false;

// inFlight は、この herdr app の中で処理中の依頼（`<マシン>/<端末>/<番号>`）である。探索（poll）と知らせの処理（wakeLoop）は並んで動くので、
// 同じ依頼を両方が処理しない守りはこの集合で行う（#469）。mod の写しが複数あっても、同じ herdr app の中では 1 つの写しだけが処理する。
// モジュールのコードは写しの間で 1 つなので、写しの間で共有する（JavaScript は 1 本のスレッドで動くので、調べて足す間に割り込まれない）。
const inFlight = new Set();

// SERVE_ROUNDS は、1 つの端末の依頼を処理している間に書かれた次の依頼を、読み直さずに続けて処理する回数の上限である（serveTerminal）。
// 使い切ったら探索を起こし、残りは探索に任せる（頼み続ける端末が 1 つの処理を持ち続けない）。
const SERVE_ROUNDS = 4;

// serving は、知らせの処理（wakeLoop）が依頼を処理している数である（先回りの待ちを使えないときは、知らせで気づいた 1 つ目の依頼の処理の
// 間だけ数える。#468）。写しの間で共有する。
// 0 でない間、poll は探索を始めず、動いている探索も次の hc ls と hc get を打たずに切り上げる（知らせで処理する 1 回の往復に探索の hc ls と
// hc get を挟まない。PR #467 のレビューの必須 1）。切り上げた探索は、知らせの処理が終わった後すぐやり直す。
// #467 では探索と知らせの処理を 1 つの番（exclusive）で 1 つずつ動かしたが、探索が番を持つ間に届いた知らせの依頼が探索の終わりを待ち、
// 引き受けが遅れた（#469。2026-11-30 のオーナーの記録で、引き受けまでが 72〜100 ms から 156〜481 ms になった）。
let serving = 0;
// servingTerms は、依頼を処理している途中の端末（`<マシン>/<端末>`）と、処理している数である。探索はこの端末を飛ばす（hc get を打たない。
// 処理している側が、結果の hc label が返すラベルで続けて処理し、最後に印を付け直すか消す）。
const servingTerms = new Map();
// servedAt は、端末（`<マシン>/<端末>`。termKey）ごとの、最後に結果を書いた時刻である。探索は古い端末から処理する（serveMachine。#468）。
const servedAt = new Map();
// termKey は、マシン on の端末 address の、servingTerms と servedAt のキーを返す。
function termKey(on, address) {
  return `${on ?? ""}/${address}`;
}

// termSizes は、依頼を書いた端末（ペインの中の本体の編集の client）の、最後に見た桁と行である（窓の大きさの材料。popupSize と popupDiag。#473）。
// キーは `<マシン>/<番地>`（このコンピューターは `/<番地>`）、値は { c, r, seq }（seq は見た順の番号）。引き受けと結果の hc label と、
// 探索の hc get が返す端末の cols と rows から書く（noteSize）。材料のために hc を打たない（依頼から窓が出るまでの往復を増やさない）。写しの間で共有する。
const termSizes = new Map();
// sizeSeq は、termSizes に書いた順の番号である。sizeChanged は、端末の桁と行が前に見た値から変わったと分かった番号で、
// それより前に見たほかの端末の値は、画面の大きさを見積もるのに使わない（画面や文字の大きさが変わった後に、古い大きな値で窓がはみ出さない）。
let sizeSeq = 0;
let sizeChanged = 0;
// cell は、この herdr app の窓の画素と窓の端末の桁と行の関係の見積もり { w, h } である（learnCell）。軸ごとに
// { p0, n0, a, num, den, fit } で、「画素 = a + 桁 × 1 桁」の 1 桁は num / den、p0 と n0 は POPUP_SIZE の窓で測った画素と桁（行）である。
// 窓を出した後の窓の端末の桁と行から覚え、覚えるまでは null で、窓は POPUP_SIZE で開く。この mod が読み込まれている間だけ覚え、写しの間で共有する。
let cell = null;
// probeRun は、見積もりで開いた窓で測り直しを決めた回数の、続いている数である。unstable は、それが PROBE_MAX に達したことを表す（learnCell）。
let probeRun = 0;
let unstable = false;
// screenMem は、覚えた画面の桁と行 { c, r, mode } である（mode は覚えたときの window() の maximized と fullscreen）。タブをまたいで
// これまでに見た端末の桁と行の最大で、捨てる場合は screenCells と learnCell に書いた。写しの間で共有する。
let screenMem = null;
// probe は、次の窓を、見積もりを使わずに POPUP_SIZE で開いて 1 桁と 1 行を測り直すことを表す（learnCell）。POPUP_SIZE の窓は herdr app の
// 画面に収まる（PR #474 まで、いつもこの大きさで収まっていた）ので、切り詰めの無い値で測れる。写しの間で共有する。
let probe = false;

export default class ViImitation extends View {
  init(_props, cx) {
    // 窓の上の帯の写し（props の popup に依頼の番号）は、依頼を探さず、ドラッグの取っ手と閉じるボタンだけを出す。
    // 窓が mod の外で消えたとき（レイアウトを替えた、herdr app を閉じた）は close が呼ばれるので、そこで窓の端末を終わらせる。
    const p = popupProps();
    if (p) {
      this.popup = String(p.popup);
      this.title = typeof p.title === "string" ? p.title : "vi-imitation";
      // gen は、この帯を置いた窓の番号である（#498。endPopup が、隠すために閉じた窓と、出し直す前の窓の帯の close を見分ける）。
      this.gen = typeof p.gen === "number" ? p.gen : undefined;
      return;
    }
    this.busy = false;
    this.handled = new Set();
    this.lastPoll = 0;
    // lastFull は、最後に切り上げずに終えた探索を始めた時刻である。読み込んだ時刻から数える（#479）。0 にすると、読み込んだ直後の
    // 最初の探索が「最後に終えた探索から IDLE_POLL_MS を超えた」（forced）と扱われて切り上げず、その途中に届いた知らせの依頼の
    // 引き受けと結果の間に、探索の hc ls を打っていた。
    this.lastFull = Date.now();
    // activeAt は、マシンごとの、最後に依頼を見た時刻である（shortPoll）。
    this.activeAt = new Map();
    this.retryAt = new Map();
    this.orphans = [];
    this.nonce = Math.random().toString(36).slice(2);
    this.wakers = new Set();
    this.woken = 0;
    // herdr-app check の間は、hc を呼ばない。
    if (checking()) return;
    // 探す間隔そのものは POLL_MS と IDLE_POLL_MS で、タイマーは起こされたとき（wake）にすぐ探せるように細かく刻む。
    cx.timer.every(TICK_MS, (cx) => this.poll(cx));
  }

  // startWakers は、別のマシンごとに、依頼の印のラベルの変化を hc events で待つ係（wakeLoop）を 1 つずつ始める。
  // このコンピューター（null）は始めない（Windows などで sh が無い）。依頼に気づくまでの遅れを、探す間隔によらず縮めるためである（#452）。
  // 待てない（sh か hc events が無い、繋がらない）マシンは、FAIL_BACKOFF_MS の間は始め直さない（wakeRetryAt）。その間も、探す間隔での探索は続く。
  startWakers(cx, names) {
    this.wakers ??= new Set();
    this.wakeRetryAt ??= new Map();
    for (const on of names) {
      if (on == null || this.wakers.has(on) || (this.wakeRetryAt.get(on) ?? 0) > Date.now()) continue;
      this.wakers.add(on);
      cx.spawn(async () => {
        try {
          if (!(await this.wakeLoop(on))) this.wakeRetryAt.set(on, Date.now() + FAIL_BACKOFF_MS);
        } finally {
          this.wakers.delete(on);
        }
      });
    }
  }

  // wakeLoop は、マシン on で、依頼の印のラベル（PENDING=1）の付いた端末に変化があるまで待ち（WAKE_SCRIPT）、あれば次の探索をすぐ始めさせる。
  // 待てなければ false を返して終わる（startWakers が退いてから始め直す）。
  // 変化の知らせが短い間に続きすぎる（hc events が思った形で動かない）ときも、SSH の往復を重ねないように false で終わる。
  //
  // 変化の知らせが、依頼の印の付いた端末のラベル（type が labels）なら、探索（hc ls）とラベルの読み直し（hc get）を待たずに、
  // 知らせのラベルでその端末の依頼をすぐ処理する（serveTerminal。#465。FR-334）。2026-11-30 のオーナーの記録で、Windows から SSH 越しの
  // hc の 1 回が 70〜80 ms かかり、探索と読み直しの 2 回が依頼ごとの遅れになっていた。
  // 知らせのラベルで処理するときは、動いている探索の終わりを待たない（#469）。同じ依頼を探索と二重に処理しない守りは、処理中の依頼の
  // 集合（inFlight）で行う。処理している間（serving）は、poll は探索を始めず、動いている探索は次の hc ls と hc get を打たずに切り上げる
  // （引き受けと結果の間に探索の 2 往復を挟まない。PR #467 のレビューの必須 1）。定期の探索の時刻はずらさない（ずらすと、同じ端末から
  // 間隔より短く依頼が続く間、取りこぼした別の端末の依頼と窓のコマンドの終わりを誰も拾わない。PR #467 の再レビューの必須）。
  // 処理している間は待っていないので、その間に別の端末へ書かれた依頼は知らせに出ない。処理できない知らせ（依頼の無いラベル、処理の誤り）の
  // ときと、知らせで処理した後は、探索を起こして拾う。ただし先回りの待ち（下）で結果を書いたときは起こさない。
  // 記録の書き出し（flushTrace）は待たずに、すぐ次の待ちを始める（書き出しの往復を次の依頼の前に挟まない。#469）。
  // 待つたびに、結果と長さを調べるための記録に残す（kind が wake。オーナーの記録で、待ちが効いているかを見るため）。
  // 知らせで処理したら、待った長さ（waited_ms。知らせを受けてから処理を始めるまで）と処理の長さ（ms）の行（name が served）も書く。
  //
  // 先回りの待ち（#476）: 知らせで依頼を処理し始めるときに、次の待ちを WAKE_SCRIPT の $2=2 で先に始めておき、処理の後はそれを待つ。
  // 結果を書いてから待ちを掛け直すまでに書かれた依頼（結果を読んだ本体がすぐ書く次の依頼）は、掛け直した待ちの変化の行に出ず、処理の後の
  // 探索の hc ls と hc get を待っていた。先回りの待ちは、処理の間とその後に書かれた依頼を変化の行で受ける（hc events の変化の行の形は、
  // 2026-11-30 にこのホストの hc 0.1.22 で確かめたもの）。先回りの待ちで結果を書いたときは、処理の後の探索を起こさない（起こすと、
  // 先回りの待ちで気づいた依頼の処理と探索の hc ls が並ぶ）。
  // 最初の行（今の様子）の形は確かめていないので、形が想定と違えば（4）、今までどおり処理の後に探索を起こし、このマシンでは先回りをやめる
  // （想定と違う形で今までより遅くしない。PR #484 のレビューの必須 1）。記録の行に、最初の行の形の要約（first）を書く。
  async wakeLoop(on) {
    let quick = 0;
    // ahead は、先回りの待ちを使うことを表す。next は、先回りで始めた次の待ちである。
    let ahead = true;
    let next = null;
    // lastTerm は、直前に知らせで処理した端末（知らせの番地）である。
    let lastTerm = null;
    for (;;) {
      const pre = next !== null;
      const w = await (next ?? this.wakeWait(on, false));
      next = null;
      // early は、先回りの待ちが、処理の終わりより前に戻ったときの結果である。
      let early = null;
      const { r, line, first, started } = w;
      const got = Date.now();
      // 1 は変化の行、3 は引き受けられていない依頼を持つ最初の行（先回りの待ちだけ）、4 は形の違う最初の行（先回りの待ちだけ）である。
      const ev = r === "1" ? labelsEvent(line) : r === "3" ? firstLineEvent(line, lastTerm, this, on) : null;
      const wcur = { on, id: null, op: "wake", from: null };
      record(
        wcur,
        on,
        "wake",
        r || "fail",
        undefined,
        { ms: got - started, terminal: ev?.terminal ?? null, ahead: pre || undefined, first: pre ? firstShape(first) : undefined },
        ["0", "1", "3", "4"].includes(r) ? undefined : line,
        { start: new Date(started).toISOString() },
      );
      if (!["0", "1", "3", "4"].includes(r)) {
        flushSoon();
        return false;
      }
      if (r === "4") ahead = false;
      let wrote = false;
      if (r !== "0") {
        this.activeAt.set(on, got);
        if (ev && ev.labels[PENDING] === "1" && Object.keys(ev.labels).some((k) => k.startsWith(REQ))) {
          lastTerm = ev.terminal;
          if (ahead) {
            // 処理する依頼の番号を渡す（先回りの待ちが、自分の依頼を引き受けられていない依頼と数えない）。番号は英数字に限る（sh に渡すため）。
            const own = Object.keys(ev.labels)
              .filter((k) => k.startsWith(REQ))
              .map((k) => k.slice(REQ.length))
              .filter((id) => /^[A-Za-z0-9_-]+$/.test(id));
            next = this.wakeWait(on, true, own);
            next.then((v) => (early = v));
          }
          const address = machineOf(on, ev.terminal)[1];
          const cur = { on, id: null, op: "wake", from: address };
          const t0 = Date.now();
          // eventOf は、待ちの結果 v が引き受けられる依頼を持つ端末の知らせなら、それを返す（r が 1 か 3）。
          const eventOf = (v) => {
            if (v?.r !== "1" && v?.r !== "3") return null;
            const e = v.r === "1" ? labelsEvent(v.line) : firstLineEvent(v.line, ev.terminal, this, on);
            return e && e.labels[PENDING] === "1" && Object.keys(e.labels).some((k) => k.startsWith(REQ)) ? e : null;
          };
          // watch は、続けての処理の間の見張りの待ちである（#468。PR #485 のレビューの必須）。先回りの待ちが同じ端末の次の依頼で戻ると、
          // その後の続けての処理の間は誰も待っておらず、別の端末へ書かれた依頼に気づけなかった。続けて処理するとき（onNext）に、先回りの
          // 待ち（か前の見張り）が同じ端末で戻っていれば、その端末の依頼の番号を own に足した見張りを始める。続けての処理が無ければ始めない
          // （1 つの依頼だけの処理と、結果を読んですぐ書かれた次の依頼の処理では、待ちを増やさない）。
          let watch = null;
          let watched = null;
          const sameTerm = (v) => eventOf(v)?.terminal === ev.terminal;
          const startWatch = (labels) => {
            const ids = new Set();
            for (const src of [ev.labels, labels, eventOf(watched ?? early)?.labels ?? {}]) {
              for (const k of Object.keys(src ?? {})) {
                if (k.startsWith(REQ) && /^[A-Za-z0-9_-]+$/.test(k.slice(REQ.length))) ids.add(k.slice(REQ.length));
              }
            }
            const w2 = this.wakeWait(on, true, [...ids]);
            watch = w2;
            watched = null;
            w2.then((v) => {
              if (watch === w2) watched = v;
            });
          };
          // 先回りの待ちか見張りが、処理の間に別の端末の依頼で戻っていたら、この端末の続けての処理を切り上げてそちらへ移る（yieldNow。#468）。
          const other = (v) => {
            const e = eventOf(v);
            return !!e && e.terminal !== ev.terminal;
          };
          const yieldNow = () => other(early) || other(watched);
          // 先回りの待ちを使えない（使っていない、形の違う最初の行で戻った）ときは、探索を止める数（serving）に入れるのを、知らせで気づいた
          // 1 つ目の依頼の処理の間だけにし、同じ端末の依頼を続けて処理する 2 回目からは外して探索を起こす（onNext。#468）。処理の間に別の端末へ
          // 書かれた依頼は探索でしか拾えないので、止めたままだと、続けての処理が終わるまで誰も拾わない（偽の herdr で 150 ms 間隔のとき
          // 2.0〜2.9 秒）。続けて処理している端末は、探索が飛ばす（servingTerms）。先回りの待ちを使えるときは外さない（別の端末の依頼は
          // yieldNow で移り、処理の間に書かれた次の依頼の往復に探索の hc ls と hc get を挟まない）。
          let held = true;
          const release = () => {
            if (!held) return;
            held = false;
            serving--;
          };
          const onNext = (labels) => {
            if (next !== null && early?.r !== "4") {
              // 先回りの待ちを使える。待ちが同じ端末で戻っていて、見張りが動いていない（か同じ端末で戻った）なら、見張りを始める。
              // 見張りは先回りの待ちと同じく処理と並んで動く hc events で、処理の往復に hc を足さない（3 回目の処理から始めると、
              // t1 の 2 つ目の後に書いた t2 が 1 回ぶん遅れた）。
              if ((watch === null && sameTerm(early)) || (watch !== null && sameTerm(watched))) startWatch(labels);
              return;
            }
            // 続けて処理する回ごとに探索を起こす（1 回目の探索の後に別の端末へ書かれた依頼も拾う）。
            release();
            this.woken = Date.now();
          };
          serving++;
          try {
            wrote = await this.serveTerminal(on, address, ev.labels, cur, { yieldNow, onNext });
          } catch {
            // 探索で読み直す。
          } finally {
            release();
          }
          // 見張りが別の端末の依頼で戻っていたら、次はそれを処理する（先回りの待ちの結果は同じ端末の依頼で、続けての処理が片付けたか、
          // 印を付け直した残りは次の先回りの待ちの最初の行で拾う）。戻っていない見張りは捨てる（次に引き受けられていない依頼が書かれたときに
          // 戻って終わる）。
          if (other(watched)) next = Promise.resolve(watched);
          watch = null;
          record(cur, on, "wake", "served", undefined, { waited_ms: t0 - got, ms: Date.now() - t0, terminal: ev.terminal, ahead: next !== null || undefined }, undefined);
          flushSoon();
        }
        // 先回りの待ちで結果を書いたとき（この待ちが結果を書いたかで決める。ほかの処理が書いた数で決めない）のほかは、探索を起こす。
        // 先回りの待ちが処理の間に形の違う最初の行（4）で戻っていたら、今までと同じく、すぐ探索を起こす（次の回まで遅らせない）。
        if (!(next !== null && wrote && early?.r !== "4")) this.woken = Date.now();
      }
      // 結果を書いた待ちは、短くても数えない（依頼が続くのは hc events の不具合でない）。
      quick = !wrote && got - started < WAKE_QUICK_MS ? quick + 1 : 0;
      if (quick > WAKE_QUICK_MAX) {
        if (next) await next;
        return false;
      }
      if (!machineNames().includes(on)) {
        if (next) await next;
        return true;
      }
    }
  }

  // wakeWait は、マシン on で WAKE_SCRIPT を 1 回動かし、{ r（1 行目）, line（2 行目）, first（先回りの待ちの最初の行）, started } を返す。
  // ahead なら先回りの待ち（$2=2）にし、処理している依頼の番号 own を $3 に渡す。投げない（動かせなければ r が空で、line に誤り）。
  async wakeWait(on, ahead, own = []) {
    const started = Date.now();
    try {
      const args = ["-c", WAKE_SCRIPT, "sh", `${PENDING}=1`, ahead ? "2" : "0", own.join(" ")];
      const out = await exec("sh", args, { on, timeout: WAKE_TIMEOUT_MS });
      const lines = String(out.stdout ?? "").split("\n");
      return { r: (lines[0] ?? "").trim(), line: (lines[1] ?? "").trim(), first: ahead ? (lines[2] ?? "").trim() : "", started };
    } catch (e) {
      return { r: "", line: errorText(e), first: "", started };
    }
  }

  // poll は、前の探索が終わっていて、次に探す時刻を過ぎていれば、すべてのマシンの依頼を探して処理する。表示が変わったときだけ描き直す。
  // 知らせの処理（wakeLoop）が依頼を処理している間（serving）は探さない（その処理の間に hc ls と hc get を打たない）。
  // ただし、最後に終えた探索から IDLE_POLL_MS を超えたら、知らせの処理の間でも、切り上げない探索を始める（知らせの処理が途切れなく続いても、
  // 取りこぼした依頼と窓のコマンドの終わりを拾う。PR #467 の 3 回目のレビューの推奨 1）。
  poll(cx) {
    // 窓がある間は、刻みごとにタブの移り変わりを見て、窓を隠すか出し直す（#498。hc を打たない）。
    if (popups.size > 0) followTabs();
    const now = Date.now();
    const interval = this.shortPoll(now) ? POLL_MS : IDLE_POLL_MS;
    // 起こされた（知らせの処理の後、処理できない知らせ、切り上げた探索）なら、間隔を待たずに探す。
    const woken = this.woken > this.lastPoll;
    if (this.busy || (!woken && now - this.lastPoll < interval - 50)) return;
    const forced = now - this.lastFull >= IDLE_POLL_MS;
    if (serving > 0 && !forced) return;
    this.busy = true;
    this.lastPoll = now;
    cx.spawn(async (cx) => {
      try {
        await this.scan(cx, forced);
      } finally {
        this.busy = false;
      }
    });
  }

  // shortPoll は、短い間隔（POLL_MS）で探すかを返す。窓が開いている間（中のコマンドの終わりにすぐ気づくため）と、
  // hc events で待てていないマシン（このコンピューターを含む）で IDLE_AFTER_MS の内に依頼を見たときである。
  // 隠している窓（#498）だけのときは短くしない（別のタブで長く作業する間、SSH 越しの hc を打ち続けない。PR #499 のレビューの推奨 3）。
  // 隠している端末の終わりには、IDLE_POLL_MS の探索の watchPopups で気づく。本体の popup_close は依頼なので、知らせの経路ですぐ処理する。
  shortPoll(now) {
    if (popupShown()) return true;
    for (const [on, t] of this.activeAt) {
      if (now - t < IDLE_AFTER_MS && !this.wakers.has(on)) return true;
    }
    return false;
  }

  // scan は、すべてのマシンの依頼を探して処理する（poll の 1 回の探索）。
  // forced でなければ、知らせの処理が始まったら（serving）、次の hc ls と hc get を打つ前に切り上げ、探索を起こし直す（woken）。
  // 調べるための記録に、探索の長さとマシンごとの依頼の hc ls の長さ（ls_ms。キーはマシンの名前で、このコンピューターは ""）の行
  // （kind が scan、name が done か cut）を、記録を取るマシンごとに書く（#469）。
  async scan(cx, forced = false) {
    const started = Date.now();
    // このコンピューター（null）は最後に探す（#468。知らせで待てるのは別のマシンで、取りこぼしもそちらにある。このコンピューターの hc ls を
    // 先に打つと、その間に知らせの処理が始まって、別のマシンの hc ls の前に切り上げることが多かった。PR #470 のレビューの推奨 1）。
    const all = machineNames();
    const names = [...all.filter((on) => on !== null), ...all.filter((on) => on === null)].filter((on) => (this.retryAt.get(on) ?? 0) <= Date.now());
    this.startWakers(cx, names);
    // 調べるための記録の目印を確かめる（マシンごとに TRACE_CHECK_MS に 1 回）。
    for (const on of names) await refreshTrace(on);
    const cut = () => !forced && serving > 0;
    const ls = {};
    let done = false;
    try {
      if (cut()) return;
      await watchPopups();
      await this.reapOrphans();
      for (const on of names) {
        if (cut()) return;
        try {
          if (!(await this.serveMachine(on, names, { cut, ls }))) return;
          this.retryAt.delete(on);
        } catch {
          // このマシンで hc を動かせない（hc が無い、PATH に無い、繋がらない）。しばらく探さず、ほかのマシンは続ける。
          // 誤りは、hc の呼び出しごとの記録（hc の行）に残る。レイアウトに置いた帯は何も描かない（#619）。
          this.retryAt.set(on, Date.now() + FAIL_BACKOFF_MS);
        }
      }
      done = true;
    } finally {
      if (done) this.lastFull = started;
      else this.woken = Date.now();
      for (const on of names) {
        record({ on, id: null, op: "scan", from: null }, on, "scan", done ? "done" : "cut", undefined, { ms: Date.now() - started, ls_ms: ls, forced }, undefined, {
          start: new Date(started).toISOString(),
        });
      }
      flushSoon();
    }
  }

  // reapOrphans は、新しい端末を見つけられずに誤りを返した依頼の端末が後から現れていたら、hc kill で閉じる。
  // 期限（ORPHAN_MS）を過ぎた依頼は忘れる。
  async reapOrphans() {
    const now = Date.now();
    this.orphans = this.orphans.filter((o) => o.until > now);
    for (const o of [...this.orphans]) {
      const cur = { on: o.on, id: o.id, op: "orphan", from: null };
      try {
        const out = await hcRun(["ls", "--json", "--label", `${SPLIT}=${o.id}`], o.on, cur);
        const terms = JSON.parse(out).terminals ?? [];
        for (const t of terms) await hcRun(["kill", t.address], o.on, cur);
        if (terms.length > 0) this.orphans = this.orphans.filter((x) => x !== o);
      } catch {
        // 次の探索で読み直す。
      }
    }
  }

  // serveMachine は、マシン on（null はこのコンピューター）の、依頼の印のある端末を処理する。
  // scanned は、この探索で探すマシンの名前である。
  //
  // このコンピューターの hc は、herdr app がつないだ別のマシンの端末も <マシン>/t72 の形の番地で返す
  // （2026-11-27 にオーナーの Windows の herdr app で、dev-minipc の依頼をこのコンピューターの依頼として処理し、
  // Windows の hc で hc run を動かして env が無く失敗した。#452）。前置きの付いた番地（machineOf）は、そのマシンの依頼として扱う。
  // そのマシンをこの探索で探すなら、ここでは処理しない（同じ依頼を 2 回処理しない）。探さないマシンなら、そのマシンとして処理する。
  // 依頼を処理している途中の端末（servingTerms。知らせの処理など）は飛ばす。
  // opts.cut が true を返したら、次の端末の hc get を打たずに false を返す（scan が切り上げる）。opts.ls に、hc ls の長さをマシンの名前で書く。
  async serveMachine(on, scanned = [], opts = {}) {
    const t0 = Date.now();
    let out;
    try {
      out = await hcRun(["ls", "--json", "--label", `${PENDING}=1`], on, { on, id: null, op: "scan", from: null });
    } finally {
      if (opts.ls) opts.ls[on ?? ""] = Date.now() - t0;
    }
    // 最後に結果を書いたのが古い端末から処理する（#468。頼み続ける端末の続けての処理が、取りこぼした別の端末の依頼を待たせない）。
    const terminals = (JSON.parse(out).terminals ?? [])
      .map((t, i) => ({ t, i, at: servedAt.get(termKey(...machineOf(on, t?.address))) ?? 0 }))
      .sort((a, b) => a.at - b.at || a.i - b.i)
      .map((x) => x.t);
    for (const t of terminals) {
      const [where, address] = machineOf(on, t.address);
      if (where !== on && scanned.includes(where)) continue;
      this.activeAt.set(where, Date.now());
      if (servingTerms.has(`${where ?? ""}/${address}`)) continue;
      if (opts.cut?.()) return false;
      try {
        await this.serveTerminal(where, address, null, { on: where, id: null, op: "scan", from: address });
      } catch {
        // 1 つの端末の誤り（hc ls の後に終わった端末の hc get など）で、このマシンのほかの端末の依頼を止めない。
        // 投げ上げると poll がマシンごと FAIL_BACKOFF_MS の間探さなくなり、その間の依頼を誰も引き受けない
        // （2026-11-27 にオーナーの herdr app で、見比べの左のペインからの popup の依頼が引き受けられずに残った。#452）。
        // 誤りは hc の行の記録に残る（レイアウトに置いた帯には出さない。#619）。
      }
    }
    return true;
  }

  // serveTerminal は、端末 address の依頼をすべて処理し、残りが無ければ印を消す。
  // preloaded は、既に分かっているその端末のラベル（hc events の変化の知らせ）で、あれば hc get で読まない（#465）。
  //
  // 処理している間に本体が同じ端末へ次の依頼を書くと、結果を書いた hc label の戻り値（rest）に現れる。結果の hc label は、
  // 引き受けたときのラベル（again）にほかの依頼が無ければ依頼の印も消すので、その依頼は印の無いまま残り、探索にも知らせにも
  // 見つからない（PR #467 のレビューの必須 2）。このため、rest に新しい依頼があれば、読み直さずに続けて処理する（SERVE_ROUNDS 回まで）。
  // 最後に、依頼が残っているのに印が無ければ付け直す（ほかの mod が引き受けた依頼、回数を使い切った依頼）。重ならなければ往復は増えない。
  // 残った依頼のうちに、並んで動く別の処理（探索か知らせ）が処理している依頼があれば、印はその処理に任せて触らない（その処理が最後に決める）。
  // 回数を使い切ったら、探索を起こして残りを任せる。
  // cur は、調べるための記録の行に付ける文脈（{ on, id, op, from }）である。探索と知らせの処理は並んで動くので、文脈は呼び出しごとに渡す（#469）。
  async serveTerminal(on, address, preloaded, cur, opts = {}) {
    const term = `${on ?? ""}/${address}`;
    servingTerms.set(term, (servingTerms.get(term) ?? 0) + 1);
    // wrote は、結果を 1 つでも書いたことを表す（戻り値。#476 の先回りの待ちが、探索を起こすかを決める）。
    let wrote = false;
    try {
      let labels = preloaded ?? (await hcLabels(address, on, cur));
      // rest は、依頼を処理した後の端末のラベルである（結果を書いた hc label の戻り値。処理しなければ最初に読んだもの）。
      let rest = labels;
      let round = 0;
      for (; round < SERVE_ROUNDS; round++) {
        // 2 回目からは、別の端末の依頼が待っていれば（opts.yieldNow）続けずに切り上げる。残った依頼は印を付け直し、知らせの処理が
        // 別の端末の後に拾う（#468。頼み続ける端末が SERVE_ROUNDS 回ぶん別の端末を待たせない）。
        // 続けて処理するときは、opts.onNext に今のラベルを渡して呼ぶ（先回りの待ちを使えない知らせの処理は探索を止める数から外れ、
        // 使える知らせの処理は見張りの待ちを始める）。
        if (round > 0) {
          if (opts.yieldNow?.()) break;
          opts.onNext?.(labels);
        }
        if (!(await this.serveRequests(on, address, labels, (l) => (rest = l), cur))) break;
        wrote = true;
        labels = rest;
      }
      const reqs = Object.keys(rest).filter((k) => k.startsWith(REQ));
      if (reqs.some((k) => inFlight.has(`${term}/${k.slice(REQ.length)}`))) return wrote;
      const left = reqs.length > 0;
      if (left && round === SERVE_ROUNDS) this.woken = Date.now();
      if (!left && rest[PENDING] !== undefined) {
        // rest は結果を書いた hc label の戻り値で、その後に本体が書いた依頼を知らない。印を消した hc label が返すラベルに依頼があれば
        // （消すのと本体が次の依頼と印を書くのが重なった）、印を付け直す（#468。PR #485 のレビューの推奨 2。付け直さないと、その依頼は
        // 印の無いまま、本体の付け直しまで探索にも知らせにも見つからない）。
        const after = await hcLabelSet(address, on, [`${PENDING}=`], cur);
        if (Object.keys(after).some((k) => k.startsWith(REQ)) && after[PENDING] === undefined) {
          await hcRun(["label", address, `${PENDING}=1`], on, cur);
        }
      } else if (left && rest[PENDING] === undefined) {
        await hcRun(["label", address, `${PENDING}=1`], on, cur);
      }
      return wrote;
    } finally {
      const n = (servingTerms.get(term) ?? 1) - 1;
      if (n > 0) servingTerms.set(term, n);
      else servingTerms.delete(term);
    }
  }

  // serveRequests は、端末 address のラベル labels にある依頼のうち、まだ処理していないものを処理する。
  // 結果を書くたびに、書いた後のラベルを setRest に渡す。結果を 1 つでも書いたら true を返す。
  // 引き受けの hc label の行は文脈 cur で、引き受けた後の行は依頼の文脈（依頼の番号と op）で記録する。
  async serveRequests(on, address, labels, setRest, cur) {
    let wrote = false;
    for (const key of Object.keys(labels)) {
      if (!key.startsWith(REQ)) continue;
      const id = key.slice(REQ.length);
      const mark = `${on ?? ""}/${address}/${id}`;
      if (this.handled.has(mark) || inFlight.has(mark)) continue;
      // ほかの mod の引き受けの印が付いている依頼には手を出さない（退く。PR #441 の再レビューの推奨 B）。
      // 自分だけの名前の印（claim）が残っていれば退かない。前の引き受けの hc label が、書けたのに誤りになった（応答だけが失われた）場合で、
      // 後から書いたほかの mod はその印を見て降りており、この mod が引き受け直さないと誰も処理しない（PR #796 のレビューの推奨 1）。
      // ほかの mod が処理していれば、claim がその印を見て降りる。
      const owner = labels[CLAIM + id];
      if (owner && owner !== this.nonce && labels[`${CLAIM}${id}.${this.nonce}`] === undefined) continue;
      inFlight.add(mark);
      try {
        // 別の herdr app（別の PC からつないだ画面）の mod と取り合わないように、引き受けの印を書いて確かめる（claim）。
        const { won, labels: again, own } = await this.claim(on, address, id, labels[key], cur);
        if (!won) {
          // 引き受けに負けたか、本体が取り下げた。この依頼は二度と引き受けない。
          this.handled.add(mark);
          setRest(again);
          continue;
        }
        if (this.handled.size > 1000) this.handled.clear();
        this.handled.add(mark);
        let req = null;
        try {
          req = JSON.parse(again[key]);
        } catch {
          req = null;
        }
        const rcur = { on, id, op: req?.op ?? null, from: address };
        // 引き受けてから結果を書き終えるまでの長さを記録に残す（#465、#459。popup と popup_show の前と後を比べる）。
        const t0 = Date.now();
        let reply;
        try {
          if (!req) throw new Error("invalid request");
          reply = await this.handle(on, address, req, rcur);
        } catch (e) {
          reply = { error: errorText(e) };
        }
        reply.id = id;
        // 引き受けたときにほかの依頼が無ければ、依頼の印も同じ hc label で消す（印を消すだけの往復を省く。#465）。
        // 処理の間に本体が次の依頼を書いていれば、書いた後のラベルに現れるので、serveTerminal が続けて処理する。
        const kvs = [`${RES}${id}=${JSON.stringify(reply)}`, `${key}=`, `${CLAIM}${id}=`];
        if (own) kvs.push(`${own}=`);
        if (!Object.keys(again).some((k) => k.startsWith(REQ) && k !== key)) kvs.push(`${PENDING}=`);
        try {
          setRest(await hcLabelSet(address, on, kvs, rcur));
        } catch (e) {
          // 窓の大きさの材料（diag）でラベルが長くなって書けなかったときは、材料を外して 1 回だけ書き直す（結果は必ず返す。#473）。
          if (reply.diag === undefined) throw e;
          reply.diag = { error: `result label failed: ${errorText(e).slice(0, 100)}` };
          kvs[0] = `${RES}${id}=${JSON.stringify(reply)}`;
          setRest(await hcLabelSet(address, on, kvs, rcur));
        }
        record(rcur, on, "req", "done", undefined, { ms: Date.now() - t0 }, reply.error, { start: new Date(t0).toISOString() });
        // 窓を出して結果を書いた後に、元の端末と同じタブの端末の桁と行を取り直す（次の窓の見積もりのため。#473）。待たない
        // （次の依頼の引き受けを遅らせない）。
        if ((req?.op === "popup" || req?.op === "popup_show") && !reply.error) refreshTab(on, address);
        wrote = true;
        if (servedAt.size > 1000) servedAt.clear();
        servedAt.set(termKey(on, address), Date.now());
      } finally {
        inFlight.delete(mark);
      }
    }
    return wrote;
  }

  // claim は、端末 address の依頼 id（中身の JSON は raw）を引き受け、{ won, labels, own } を返す。won が true なら、この mod が処理する。
  // labels は、最後に書いた hc label が返したラベルである。own は、この mod だけの印の名前で、処理した後に結果と一緒に消す（無ければ null）。
  // hc label は、書いた後の端末（ラベルを含む）を返すので、読み直しの hc get を省く（窓を出すまでの往復を 1 回減らす。#452）。
  // 引き受けの hc label が誤りなら投げる（依頼は引き受けていない扱いで、次の探索が拾う）。
  //
  // どの op でも、引き受けの印 vi-imitation.claim.<番号> に自分の nonce を書く。本体（internal/mux の ask）と先回りの待ち（WAKE_SCRIPT）は、
  // この印で引き受けられたかを見る。返ったラベルに依頼が無ければ（本体が待ちを打ち切った、ほかの mod が処理し終えた）処理しない。
  //
  // EXCLUSIVE でない op と、JSON を読めない依頼は、書いた印が自分のもののままなら処理する。hc label は比べてから書く操作を持たないので、
  // 2 つの mod がほぼ同時に書いて読むと、両方が処理しうる。
  //
  // EXCLUSIVE の op は、同じ hc label で、自分だけの名前の印 vi-imitation.claim.<番号>.<nonce> も書く（#793。FR-473。書く回数は増えない）。
  //   - 返ったラベルに、ほかの mod のこの印が無ければ処理する。印は消し合わないので、2 つの mod が書けば、後に書いた側には必ず相手の印が
  //     見え、両方が処理することは無い
  //   - ほかの mod の印があれば降りる（自分だけの印を消す）。vi-imitation.claim.<番号> は消さない（本体が引き受けを見失い、mod が無いとみなす）
  //   - 降りる hc label が返したラベルに、依頼が残っていて、結果も、ほかの mod の印も無ければ、全員が降りたとみなして引き受け直す。
  //     処理している mod の印は結果を書くまで残るので、その最中には引き受け直さない。
  //     全員が降りるのは、hc label が書いてから読むまでの間に、ほかの mod の hc label が割り込んだときである。herdr-core v0.1.22 では
  //     起きない見込みで、引き受け直しは hc の実装が変わったときの備えである。terminal_label は、書いた後にロックを放して読み直すが、
  //     その間に await が無く、server.rs は接続を 1 つのスレッドの runtime（new_current_thread）で処理する（ソースを読んだだけで、動かして
  //     確かめてはいない）。
  //     割り込むとしても、互いの印を見て降りたなら、最後に印を消した mod にはほかの印が見えず、引き受け直す。ただし、A が書く、B が書く、
  //     B が A の印を見て降りる、A が読む、の順では、A には B の vi-imitation.claim.<番号> だけが見える。A は次に書く古い mod の場合と
  //     区別できずに降り、誰も処理しない（A の読みが B の 1 往復より遅れたときに限る）
  //   - 続けて引き受けの印を書くのは CLAIM_ROUNDS 回までで、使い切ったら、降りたまま二度と引き受けない。ほかの mod も引き受けなければ依頼は残り、
  //     本体が待つ上限（mux.HerdrAppSplitWait など）で待ちを打ち切って取り下げ、誤り（ErrHerdrAppSlow）を出す
  //   - 自分だけの印を持つ mod が無いのに vi-imitation.claim.<番号> がほかの mod のものなら、自分だけの印を書かない古い mod が引き受けている。
  //     降りて、引き受け直さない。古い mod が先に自分の印を読み終えていれば、両方が処理しうる（使い方に、両方に新しい mod を入れると書いた）
  // 処理の途中で終わった mod の印は、その依頼が残る間だけ、ほかの mod に手を出させない。本体が待ちを打ち切るときに消す（withdraw）。
  // 依頼の番号は使い回されないので（internal/mux の newHerdrAppID）、残っても後の依頼に影響しない。
  async claim(on, address, id, raw, cur) {
    const key = REQ + id;
    let op = null;
    try {
      op = JSON.parse(raw)?.op;
    } catch {
      // 読めない依頼は、今までどおり引き受けて誤りを返す。
    }
    const own = EXCLUSIVE.has(op) ? `${CLAIM}${id}.${this.nonce}` : null;
    const kvs = [`${CLAIM}${id}=${this.nonce}`];
    if (own) kvs.push(`${own}=1`);
    // rival は、ラベル l に、ほかの mod だけの印があるかを返す。
    const rival = (l) => Object.keys(l).some((k) => k.startsWith(`${CLAIM}${id}.`) && k !== own);
    for (let round = 1; ; round++) {
      const again = await hcLabelSet(address, on, kvs, cur);
      const mine = again[CLAIM + id] === this.nonce;
      if (!(key in again)) {
        // 本体の取り下げか、ほかの mod の結果（どちらも依頼と印を消す）が引き受けより先に着くと、自分の印だけが残る。残すと、印だけを持つ
        // 端末になるので消す（#476。PR #484 の再レビュー）。ほかの mod の印は触らない。
        const drop = [mine ? `${CLAIM}${id}=` : null, own ? `${own}=` : null].filter(Boolean);
        if (drop.length === 0) return { won: false, labels: again, own };
        return { won: false, labels: await hcLabelSet(address, on, drop, cur).catch(() => again), own };
      }
      if (!own) return { won: mine, labels: again, own };
      const others = rival(again);
      if (mine && !others) return { won: true, labels: again, own };
      const left = await hcLabelSet(address, on, [`${own}=`], cur).catch(() => null);
      // 降りる hc label が誤りなら、ほかの mod の様子が分からないので引き受け直さない。
      if (left === null) return { won: false, labels: again, own };
      // others が無ければ、自分だけの印を書かない古い mod が後から引き受けている。
      if (!others || !(key in left) || RES + id in left || rival(left) || round >= CLAIM_ROUNDS) return { won: false, labels: left, own };
    }
  }

  // handle は、端末 address からの依頼 req を、herdr app の命令で行い、結果を返す。cur は記録の行の文脈である。
  async handle(on, address, req, cur) {
    const qual = (a) => (on ? `${on}/${a}` : a);
    const local = (a) => (on && typeof a === "string" && a.startsWith(`${on}/`) ? a.slice(on.length + 1) : a);
    switch (req.op) {
      case "split": {
        // 元の端末のペインを引き、割る、入れ替える、フォーカスを戻す先に明示する。
        // 見つからなければ割らない（利用者の別のペインを割らない。PR #441 のレビューの推奨 1）。
        const from = await paneOf(on, address, cur);
        if (!from) return { error: `no pane shows terminal ${qual(address)}` };
        // restore（#735）があれば、前に開いた版のペインが閉じ切るのを待つ（閉じかけのペインの隣で割ると、後で閉じたペインの幅が
        // 合わせた後のペインへ渡る）。待ったら、元の端末の桁を読み直す（閉じたペインの幅を受け取った後の桁にする）。
        const restore = req.direction === "left" && req.restore && typeof req.restore === "object" ? req.restore : null;
        const gone = restore ? await waitGone(on, restore.gone, cur) : null;
        if (restore) {
          const t0 = Date.now();
          await hcRun(["get", address, "--json"], on, cur).then((out) => noteSize(on, address, out)).catch(() => {});
          gone.src_ms = Date.now() - t0;
        }
        // 割る前の元の端末の桁と行（引き受けの hc label の結果。noteSize）を控える（大きさを合わせる材料。fitSplit）。
        const src = termSizes.get(sizeKey(on, address)) ?? null;
        const direction = req.direction === "down" ? "down" : "right";
        const made = await command("pane.split", { direction, pane: from, argv: req.argv }, cur);
        // run("pane.split") は、作ったペインと端末を返さないことがある（2026-11-26 にオーナーの herdr app で確かめた。#444）。
        // 返さなければ、新しい端末で動く本体の包んだスクリプトが自分に付けるラベル（SPLIT=<依頼の番号>）で端末を探し、そのペインを引く。
        let newPane = made && typeof made === "object" ? made.pane : null;
        let newTerm = made && typeof made === "object" && made.terminal ? local(made.terminal) : null;
        if (!newPane || !newTerm) {
          const found = await findSplit(on, req.id, cur);
          if (!found.terminal) {
            // 後から端末が現れたら閉じる（待つ人のいないペインを残さない）。
            this.orphans.push({ on, id: req.id, until: Date.now() + ORPHAN_MS });
            return { error: `new terminal not found (label ${SPLIT}=${req.id})` };
          }
          newTerm = found.terminal;
          newPane = found.pane;
          if (!newPane) {
            await hcRun(["kill", newTerm], on, cur).catch(() => {});
            return { error: `no pane shows the new terminal ${qual(newTerm)}` };
          }
        }
        const reply = { terminal: newTerm };
        if (req.direction === "left") {
          try {
            await command("pane.swap", { pane: newPane, target: from }, cur);
          } catch (e) {
            // 向きの違うペインを残さない。
            await command("pane.close", { pane: newPane }, cur).catch(() => {});
            return { error: errorText(e) };
          }
        }
        // フォーカスは、大きさを合わせるのを待たずに先に移し直す（focus が false のとき、合わせている間に打ったキーを新しいペインへ
        // 入れない。PR #574 のレビューの推奨 1）。pane.resize は pane を明示して渡すので、フォーカスに依らない見込みである。
        // keep があれば（本体が、カーソルのあるペインと別のペインを割らせた。#584）、focus が false のときは元のペインでなく keep の端末の
        // ペインへ戻す。keep の端末を出すペインが無ければ、元のペインへ戻して focus_error に書く。無いと分かるときは、
        // paneOf の pane.focus {terminal} を呼ばない（無い対象への pane.focus は herdr app がトーストに出す）。
        try {
          let back = from;
          if (!req.focus && typeof req.keep === "string" && req.keep) {
            const keep = paneGone(on, req.keep) ? null : await paneOf(on, req.keep, cur);
            if (keep) back = keep;
            else reply.focus_error = `no pane shows terminal ${qual(req.keep)}`;
          }
          await command("pane.focus", { pane: req.focus ? newPane : back }, cur);
        } catch (e) {
          reply.focus_error = errorText(e);
        }
        // 大きさの依頼があれば、入れ替えの後（最後の並び）で境目を動かす。どこで失敗しても、割ったペインはそのまま使う（#570）。
        // restore があれば、size より先にそれで合わせる（#735）。restore の形が違えば（fitRestore が null）、size で合わせる。
        const fit =
          (restore ? await fitRestore(on, req, src, from, address, newPane, newTerm, cur, gone) : null) ??
          (await fitSplit(on, req, src, from, address, newPane, newTerm, cur));
        if (fit?.restore && fit.why === "done") {
          // 合わせた後の新しいペイン（版）の桁は、結果を書いた後に読んで mod の記録だけに残す（#735。PR #739 のレビューの推奨 1。版は
          // 狙いに合わせる相手でないので、結果の前に hc を 1 往復待たせない）。待たない。
          readCells(on, newTerm, "c", cur, (x) => x > 0)
            .then((n) => record(cur, on, "diag", "split_end", undefined, { n_end: n }, undefined))
            .catch(() => {});
        }
        if (fit) {
          reply.diag = fit;
          record(cur, on, "diag", "split", undefined, fit, undefined);
        }
        return reply;
      }
      case "focus":
        // AGENTS.md の pane.focus {terminal}（レイアウトの端末のブロック、無ければモデルのペイン）で移す。
        // その端末を出すペインが無いと分かるときは呼ばない（無い対象への pane.focus は herdr app がトーストに出す）。
        if (paneGone(on, req.terminal)) return { error: `no pane shows terminal ${qual(req.terminal)}` };
        await command("pane.focus", { terminal: qual(req.terminal) }, cur);
        return {};
      case "focused": {
        const f = focused();
        const t = f?.terminal;
        return { focused: !!f?.pane && (t === qual(req.terminal) || t === req.terminal) };
      }
      case "popup":
        return await openPopup(on, address, req, cur);
      case "popup_show":
        return await showPopup(on, address, req, cur);
      case "popup_close":
        await closePopups((p) => p.on === on && p.from === address, true, cur);
        return {};
      case "hello":
        return { ops: OPS };
      case "resize":
        return await resizePanes(on, req, cur);
      default:
        // 本体（internal/mux の herdrAppUnknownOp）は、この前置きで古い mod を見分ける。
        return { error: `unknown op ${req.op}` };
    }
  }

  // close は、この写しのブロックが消えるときに 1 回呼ばれる（AGENTS.md の Cleanup）。窓の上の帯の写しなら、窓が mod の外で消えた
  // （レイアウトを替えた、閉じるボタン、herdr app を閉じた）ので、窓の端末を hc kill で終わらせて席を空ける。
  // mod が窓を閉じたとき（中のコマンドが終わった、popup_close）は、席は既に空いていて何もしない。
  // mod が窓を隠すために閉じたとき（followTabs）と、出し直す前の窓の帯は、席の hidden と gen で見分けて何もしない（#498）。
  async close(_cx) {
    if (this.popup) await endPopup(this.popup, false, this.gen);
  }

  render(_cx) {
    if (this.popup) {
      const t = theme();
      // 帯を押すと窓をドラッグできる（帯は押下を止めない）。閉じるボタンだけは押下を止め、窓の端末を終わらせて窓を閉じる。
      return h_flex()
        .size_full()
        .items_center()
        .justify_between()
        .px(8)
        .bg(t.chrome)
        .text_size(11)
        .text_color(t.muted)
        .child(this.title)
        .child(
          div()
            .id("vi-imitation-popup-close")
            .px(6)
            .text_color(t.foreground)
            .hover((s) => s.bg(t.hover))
            .on_mouse_down("left", (_e, cx) => cx.stop_propagation())
            .on_click(() => {
              endPopup(this.popup, true, this.gen);
            })
            .child("×"),
        );
    }
    // レイアウトに置かれた帯の写しは、文字も背景も描かない（#619。オーナーが、vi-imitation を起動していない画面でも帯に文字が出続けるのを
    // 嫌ったため）。ブロックそのものは、写しを動かし続けるために要る（AGENTS.md に、表示されるブロック無しで常駐する mod の形が無い）。
    // 利用者は、ブロックの高さを 0 にしてよい（2026-12-13 にオーナーが、0 px のブロックでもペインの分割と中央のポップアップが動くことを
    // 確かめた）。処理した件数と誤りは帯に出さず、誤りは本体のメッセージの行と記録で知らせる。
    // 根の要素の大きさを on_size_change で受け取り、窓の置き場所の材料にする（noteBand。#477）。描き直しは頼まない。
    return h_flex()
      .id("root")
      .on_size_change((size) => noteBand(size))
      .size_full();
  }
}

// paneOf は、マシン on の端末 address を出しているペインの ID を返す。無ければ null を返す。
// まず panes() から端末の番地で引く。引けなければ、pane.focus {terminal} でその端末へフォーカスを移し、
// focused() の端末がその番地と合うときだけ、そのペインを返す（AGENTS.md の pane.focus は、レイアウトの端末のブロックを先に選ぶことがある。
// そのときは focused().pane が null で、割らない）。
// focused() は pane.focus の後のフォーカスの移動を遅れて返すことがある（#589。2026-12-09 のオーナーの記録で、直後はまだ前の端末だった）。
// 合わなければ、pane.focus を打ち直さずに（無い対象への pane.focus は herdr app がトーストに出す）、FOCUS_PAUSE_S 秒の sleep を挟んで
// FOCUS_WAIT_MS か FOCUS_POLLS 回まで focused() を読み直す。mod は setTimeout を使えないので、間は exec の sleep で取る
// （readCells と同じ。sleep が無いマシンでは間を挟まずに読み直し、回数で止まる）。合わないまま終われば null を返す。
// 読み直したときは、回数と長さを記録の diag の行に残す。
async function paneOf(on, address, cur) {
  const names = on ? [`${on}/${address}`, address] : [address];
  let list = [];
  try {
    list = panes() ?? [];
  } catch {
    list = [];
  }
  const p = list.find((x) => x && x.id && names.includes(x.terminal));
  if (p) return p.id;
  await command("pane.focus", { terminal: names[0] }, cur);
  const t0 = Date.now();
  const deadline = t0 + FOCUS_WAIT_MS;
  let pane = null;
  let reads = 0;
  for (; reads < FOCUS_POLLS && (reads === 0 || Date.now() < deadline); reads++) {
    if (reads > 0) {
      const opts = { timeout: HC_TIMEOUT_MS };
      if (on) opts.on = on;
      await exec("sleep", [FOCUS_PAUSE_S], opts).catch(() => {});
    }
    const f = focused();
    if (f?.pane && names.includes(f.terminal)) {
      pane = f.pane;
      reads++;
      break;
    }
  }
  if (reads > 1) record(cur, on, "diag", "paneOf", { terminal: names[0] }, { pane, reads, ms: Date.now() - t0 }, undefined);
  return pane;
}

// fitSplit は、split の依頼 req に大きさ（req.size。元のペインに対する新しいペインの百分率）があれば、割った後のペインの境目を
// pane.resize で動かし、新しいペインの幅（down なら高さ）を百分率に合わせる（#570）。大きさが無ければ何もせずに null を返す
// （今までどおり半分のまま）。合わせたら、材料と結果（下の diag）を返す。投げない（合わせられなくても、割ったペインを使う）。
//
// 換算: herdr app は、ペインの大きさを px で mod に教えない（panes() に大きさが無い）。そこで桁（行）で数える。
//   元のペインの大きさ   割る前の元の端末の桁（行）src（引き受けの hc label が返した cols と rows。noteSize）
//   狙い                 round(src × size / 100)（1 以上）
//   今の大きさ           割った後（left は入れ替えた後）の新しい端末の桁（行）。hc get で読む。pane.split は元のペインを半分に分けるので、
//                        半分の見込み（境目の 1 桁を引いた floor((src − 1) / 2) から ceil(src / 2) まで）の前後 FIT_HALF_SLACK 桁に
//                        入るまで、FIT_WAIT_MS まで読み直す（splitHalf）。端末がペインに合わせ終わる前の値（待たせた端末の 200 × 120、
//                        80 × 24 など）を使わないため（PR #574 のレビューの必須 1）。入らないまま終われば、pane.resize を呼ばずに
//                        why "no-new" を返す（最後に読んだ値を n1_seen に書く。半分のまま。splitCell も変えない）
//   1 桁（1 行）の px    前の fitSplit で測った値（splitCell。from "split"）、窓の測り（cell。from "popup"）、settings() の font_size から
//                        幅 0.6 × font_size × terminal_cell_width、高さ 1.2 × font_size × terminal_line_height（from "settings"。仮の比）、
//                        FIT_CELL（from "default"）の順に使う
//   px                   round(|今の大きさ − 狙い| × 1 桁の px)
// 動かした後、新しい端末の桁（行）が変わるまで読み直し（FIT_WAIT_MS まで）、動いた桁（行）と px から 1 桁の px を測る（FIT_LEARN_MIN 桁
// 以上動いたときだけ。CELL_W と CELL_H の範囲なら splitCell に覚える）。狙いとまだ FIT_TOL_CELLS を超えて違えば、測った 1 桁の px で
// もう 1 回だけ動かす（1 桁の px が仮の値でも、2 回目で合う）。
//
// 動かす境目: pane.resize {direction, pane, px} は、AGENTS.md に「その軸の最も近い境目を、ドラッグと同じく px だけ動かす」とある。
// どちらの境目かは文書で決まらないので、pane の direction の側の境目を direction へ動かすと読む（h/j/k/l で境目を動かす使い方と同じ。
// 実物で確かめていない）。割ったペインの境目は、元のペインと新しいペインの間にある。新しいペインを小さくするときは元のペインを、
// 大きくするときは新しいペインを pane に渡し、境目がそのペインの direction の側にあるようにする（ほかのペインとの境目を動かさない）。
//   right: 小さく {pane: 元, direction: right}、大きく {pane: 新, direction: left}
//   left（入れ替えた後、新しいペインが左）: 小さく {pane: 元, direction: left}、大きく {pane: 新, direction: right}
//   down: 小さく {pane: 元, direction: down}、大きく {pane: 新, direction: up}
// 動かした後に新しいペインが狙いと逆に動いたら（読みが違った）、合わせ直さずに why "wrong-way" を返す。
//
// diag（結果の diag と、記録の diag の行。本体は server の記録の split の行に写す）:
//   pct 依頼の百分率、axis 合わせる軸（c は桁、r は行）、src 元の端末の割る前の桁（行）、target 狙い、n1 割った後の新しい端末の桁（行）、
//   unit 最初に使った 1 桁（1 行）の px と出どころ { px, from }、steps 動かした各回 { direction, pane（from か new）, px, n（動かした後の
//   新しい端末の桁か行。読めなければ null）, ms, error }、learned 測った 1 桁の px（測れなければ無し）、why 終わり方
//   （"done" 動かした、"close" 動かすまでもない、"no-src" 元の端末の桁と行を知らない、"no-new" 新しい端末の桁と行が半分の見込みに
//    入らない（読めないか、ペインに合わせる前の値のまま）、"error" pane.resize が誤りになった、"unmeasured" 動かした後に桁（行）が変わらない、
//    "wrong-way" 逆に動いた、"throw" 途中で投げた）、
//   n1_seen "no-new" のときに最後に読んだ新しい端末の桁（行）、
//   f1 と f2 元の端末（fromTerm）の、割った後で動かす前と、動かした後の桁（行）（読めなければ null。f2 は動かしたときだけ）。
//   新しい端末の桁が変わらないとき（unmeasured）に、ほかの境目が動いたかを後から見分けるための材料である（PR #574 のレビューの推奨 2）
async function fitSplit(on, req, src, from, fromTerm, newPane, newTerm, cur) {
  const pct = Number(req?.size);
  if (!(pct > 0 && pct <= 100)) return null;
  const axis = req.direction === "down" ? "r" : "c";
  const diag = { pct, axis, src: null, target: null, n1: null, unit: null, steps: [], why: null };
  const fromCells = async () => readCells(on, fromTerm, axis, cur, () => true).catch(() => null);
  await fitSteps(on, req, src, from, newPane, newTerm, cur, diag, axis, fromCells);
  if (diag.steps.length > 0) diag.f2 = await fromCells();
  return diag;
}

// splitHalf は、元のペインの桁（行）total を半分に割ったときの、新しいペインの桁（行）の見込みの範囲 [lo, hi] を返す（fitSplit の n1）。
function splitHalf(total) {
  return [Math.max(1, Math.floor((total - 1) / 2) - FIT_HALF_SLACK), Math.ceil(total / 2) + FIT_HALF_SLACK];
}

// fitSteps は、fitSplit の本体で、diag を書き足す。投げない。fromCells は、元の端末の桁（行）を読む。
async function fitSteps(on, req, src, from, newPane, newTerm, cur, diag, axis, fromCells) {
  const pct = diag.pct;
  try {
    const total = src ? src[axis] : null;
    if (!(total > 0)) {
      diag.why = "no-src";
      return diag;
    }
    diag.src = total;
    const target = Math.max(1, Math.round((total * pct) / 100));
    diag.target = target;
    const [lo, hi] = splitHalf(total);
    const seen = {};
    const n1 = await readCells(on, newTerm, axis, cur, (n) => n >= lo && n <= hi && n < total, seen);
    if (n1 == null) {
      diag.why = "no-new";
      diag.n1_seen = seen.last ?? null;
      return diag;
    }
    diag.n1 = n1;
    diag.f1 = await fromCells();
    const k = axis === "c" ? "w" : "h";
    const unit = cellUnit(k);
    diag.unit = { px: Math.round(unit.px * 100) / 100, from: unit.from };
    // move は、新しいペインの桁（行）を now から target へ近づけるように境目を動かし、動かした後の桁（行）を返す（読めなければ null）。
    const move = async (now, u) => {
      const shrink = now > target;
      const toward = { right: "right", left: "left", down: "down" }[req.direction] ?? "right";
      const back = { right: "left", left: "right", down: "up" }[req.direction] ?? "left";
      const step = await moveBorder(on, cur, {
        pane: shrink ? from : newPane,
        label: shrink ? "from" : "new",
        direction: shrink ? toward : back,
        px: Math.round(Math.abs(now - target) * u),
        term: newTerm,
        axis,
        now,
      });
      diag.steps.push(step);
      return step.error ? null : step.n;
    };
    if (Math.abs(n1 - target) <= FIT_TOL_CELLS) {
      diag.why = "close";
      return diag;
    }
    const n2 = await move(n1, unit.px);
    const s1 = diag.steps[0];
    if (s1.error) {
      diag.why = "error";
      return diag;
    }
    if (n2 == null) {
      diag.why = "unmeasured";
      return diag;
    }
    // 狙いの側へ動いたか（小さくしたなら減った、大きくしたなら増えた）。
    if (Math.sign(n1 - n2) !== Math.sign(n1 - target)) {
      diag.why = "wrong-way";
      return diag;
    }
    const moved = Math.abs(n1 - n2);
    let u = null;
    if (moved >= FIT_LEARN_MIN) {
      const v = s1.px / moved;
      const [lo, hi] = k === "w" ? CELL_W : CELL_H;
      if (v >= lo && v <= hi) {
        u = v;
        splitCell[k] = v;
        diag.learned = Math.round(v * 100) / 100;
      }
    }
    if (u != null && Math.abs(n2 - target) > FIT_TOL_CELLS) {
      const n3 = await move(n2, u);
      if (diag.steps[1]?.error) {
        diag.why = "error";
        return diag;
      }
      if (n3 == null) {
        diag.why = "unmeasured";
        return diag;
      }
    }
    diag.why = "done";
    return diag;
  } catch (e) {
    diag.why = "throw";
    diag.error = errorText(e).slice(0, 200);
    return diag;
  }
}

// cellUnit は、軸 k（w は 1 桁の幅、h は 1 行の高さ）の px の見込みと出どころ { px, from } を返す（fitSplit の換算）。投げない。
function cellUnit(k) {
  if (splitCell[k] > 0) return { px: splitCell[k], from: "split" };
  if (cell?.[k]?.den > 0) return { px: cell[k].num / cell[k].den, from: "popup" };
  try {
    const s = settings();
    const fs = Number(s?.font_size);
    if (fs > 0) {
      const mul = Number(k === "w" ? s?.terminal_cell_width : s?.terminal_line_height);
      const m = mul > 0 ? mul : 1;
      return { px: (k === "w" ? 0.6 : 1.2) * fs * m, from: "settings" };
    }
  } catch {
    // 読めない。
  }
  return { px: FIT_CELL[k], from: "default" };
}

// readCells は、マシン on の端末 address の桁（axis が c）か行（r）を hc get で読み、ok を満たす値を返す（fitSplit）。
// 満たさなければ FIT_PAUSE_S 秒の sleep を挟んで、FIT_WAIT_MS か FIT_POLLS 回まで読み直す。読めないか満たさないまま終われば null を返す。
// sleep が無いマシン（Windows など）では間を挟まずに読み直す（回数で止まる）。
// seen があれば、最後に読めた値を seen.last に書く（fitSplit の n1_seen）。
async function readCells(on, address, axis, cur, ok, seen = null) {
  const deadline = Date.now() + FIT_WAIT_MS;
  for (let i = 0; i < FIT_POLLS && Date.now() < deadline; i++) {
    if (i > 0) {
      const opts = { timeout: HC_TIMEOUT_MS };
      if (on) opts.on = on;
      await exec("sleep", [FIT_PAUSE_S], opts).catch(() => {});
    }
    let t = null;
    try {
      t = terminalSize(await hcRun(["get", address, "--json"], on, cur));
    } catch {
      t = null;
    }
    const n = t ? t[axis] : null;
    if (n != null && seen) seen.last = n;
    if (n != null && ok(n)) return n;
  }
  return null;
}

// moveBorder は、境目を 1 回動かす（pane.resize {direction, pane, px}）。動かした後に、端末 term の桁（axis が c）か行（r）が now から
// 変わるまで読み直し（readCells。FIT_WAIT_MS まで）、記録の 1 歩 { direction, pane（label。無ければペインの ID）, px, n（動かした後の
// 桁か行。読めなければ null）, ms, error（pane.resize の誤り。あれば n は null） } を返す。border があれば、記録の 1 歩に border として書く
// （fitRestore がどの境目を動かしたか）。投げない。
// どの境目が動くかは、fitSplit の「動かす境目」の読み（pane の direction の側の境目を direction へ動かし、pane を広げる）に従う。
// fitSplit、fitRestore（#735）と、拡張機能が境目を動かす依頼（#736 の pane/resize）が使う。
async function moveBorder(on, cur, { pane, label, direction, px, term, axis, now, border }) {
  const step = { direction, pane: label ?? pane, px, n: null };
  if (border) step.border = border;
  const t0 = Date.now();
  try {
    await command("pane.resize", { direction, pane, px }, cur);
  } catch (e) {
    step.error = errorText(e).slice(0, 200);
    step.ms = Date.now() - t0;
    return step;
  }
  step.n = await readCells(on, term, axis, cur, (n) => n > 0 && n !== now).catch(() => null);
  step.ms = Date.now() - t0;
  return step;
}

// fitBorder は、1 つの境目を動かして、端末 term の桁（axis が c）か行（r）を now から target にする（#735。#736 の pane/resize からも
// 呼べる形にした）。grow は term の桁を増やす動かし方 { pane, label, direction, border }、shrink は減らす動かし方で、null ならその向きへは
// 動かさない（戻せない向きの境目。why "one-way"）。u は 1 桁（1 行）の px の見込みである。
// 最大 moves 回（既定は FIT_BORDER_MOVES）動かす。動かした px と動いた桁を learn（{ px, cells }。呼び出し側が続けて使う）に足し、
// 足した桁が FIT_LEARN_MIN 以上なら、その比から 1 桁の px を測り直して（CELL_W、CELL_H の範囲なら splitCell にも覚える）次の回に使う。
// 1 回ごとの比でなく足した比にするのは、境目の位置の端数（1 桁に満たない px）で、少し動かした回の比が大きくぶれるためである。
// 狙いと逆の向きに動かし方が無いとき（行き過ぎたら戻せない）は、半桁ぶん控えて狙い（d 桁）の手前に止める（d − 0.5 桁ぶんの px。d が 1 なら
// 1 桁ぶん）。止まった手前の分は次の回か、呼び出し側が動かす。cautious なら、1 回目はさらに見込みの FIT_CAUTION 倍だけ動かす
// （1 桁の px が測ったものでないときに、見込みが大きすぎても行き過ぎない）。
// 動かした各回を steps に足し、{ n（最後に読んだ桁か行）, u（最後の 1 桁の px）, why } を返す。why は、"done" 狙いになった、
// "one-way" 狙いへの向きに動かせない、"error" pane.resize の誤り、"unmeasured" 動かした後に桁が変わらない、"wrong-way" 逆へ動いた、
// "left" 回数を使い切った、のどれかである。投げない。
async function fitBorder(on, cur, { term, axis, now, target, grow, shrink, u, steps, learn = { px: 0, cells: 0 }, moves = FIT_BORDER_MOVES, cautious = false }) {
  const k = axis === "c" ? "w" : "h";
  let n = now;
  for (let i = 0; i < moves; i++) {
    if (n === target) return { n, u, why: "done" };
    const way = n < target ? grow : shrink;
    if (!way) return { n, u, why: "one-way" };
    const back = n < target ? shrink : grow;
    const d = Math.abs(target - n);
    const f = cautious && i === 0 && d >= FIT_LEARN_MIN ? FIT_CAUTION : 1;
    const cells = back || d === 1 ? d : d - 0.5;
    const px = Math.max(1, Math.round(cells * u * f));
    const step = await moveBorder(on, cur, { ...way, px, term, axis, now: n });
    steps.push(step);
    if (step.error) return { n, u, why: "error" };
    if (step.n == null) return { n, u, why: "unmeasured" };
    if (Math.sign(step.n - n) !== Math.sign(target - n)) return { n: step.n, u, why: "wrong-way" };
    learn.px += px;
    learn.cells += Math.abs(step.n - n);
    if (learn.cells >= FIT_LEARN_MIN) {
      const v = learn.px / learn.cells;
      const [lo, hi] = k === "w" ? CELL_W : CELL_H;
      if (v >= lo && v <= hi) {
        u = v;
        splitCell[k] = v;
      }
    }
    n = step.n;
  }
  return { n, u, why: n === target ? "done" : "left" };
}

// fitRestore は、split の left の依頼 req に restore（{ new, from, gone }。internal/mux の SplitOptions.Restore。#735）があれば、割って
// 入れ替えた後の新しいペイン（左）と元のペイン（右）の桁を、前に同じペインの左に開いた見比べの版のペインが閉じる直前の桁 new と from に
// 合わせる。restore が無いか形が違えば null を返す（呼び出し側は今までどおり fitSplit で size を見る）。
// 合わせたら材料と結果（下の diag）を返す。投げない（合わせられなくても、割ったペインを使う）。
//
// 閉じた版のペインの幅を herdr app が左隣（変更ファイルの木など）と元のペインのどちらへ渡すかは分かっていない（#735 の issue の表）。
// そこで、渡った先を当てて戻すのでなく、割った後の 2 つの端末（新しいペインと元のペイン）の桁を狙いに合わせ、足りない分は、閉じた版の幅を
// 受け取ったと確かめられた左隣からだけ取り戻す。
//   g     新しいペインと元のペインの桁の和が new + from に足りない分（割った直後の桁 n1 と f1 から）
//   ov    割ったときに消える境目の分（割る前の元の端末の桁 src − n1 − f1。herdr app の境目は 1 桁でなく、2026-12-21 のオーナーの記録で 4 桁ほど）
//   受け取った分  restore.others（server が覚えた、閉じる直前のほかのペインの桁）の端末ごとに、今の桁 − 閉じる直前の桁。元のペインは src − from
//   1. 左の境目（左隣と新しいペインの間）: g が RESTORE_SLACK を超え、受け取った分の和（ほかのペインと元のペイン）が閉じた版の幅 new + ov と
//      RESTORE_SLACK の内で合えば（画面の幅が変わっておらず、閉じた版の幅だけが渡った）、最も多く受け取ったペインを左隣 L とし、
//      L の桁を「今の桁 − min(g + RESTORE_SLACK, L が受け取った分)」まで狭める（L の閉じる直前の桁を下回らない。版の桁の端数の分だけ
//      g を超えて取り戻すことを許すのは、版の桁は残りで 1 桁ずれうるので、g で止めると L が 1 桁ずつ広がっていくため）。L の桁を読んで合わせ、行き過ぎたら
//      L を広げる向き（L のペインの右の境目を右へ）で戻す（L のペインが panes() に無ければ、戻せないので手前に止める。fitBorder）
//   2. 真ん中の境目（新しいペインと元のペインの間）: 元のペインを from にする（両向きに動かせるので、行き過ぎても戻す）。新しいペインは残りになる
// 受け取った分の和が合わないとき（閉じた後に画面の幅が変わった、server が閉じた後の幅を覚えた、左隣が server の client でない、など）と、
// g が −RESTORE_SLACK より小さいときは、左の境目は動かさず、真ん中の境目だけを、今の 2 つの和を new と from の比で分ける位置へ動かす
// （mode "ratio"。オーケストレータの規則 2。PR #739 のレビューの必須 1 で、画面を 0.85 倍にした後や、閉じた後の幅を覚えた後に、
// 和の不足を左隣が受け取った分とみて動かし、木を 1 桁まで潰した）。
// g が RESTORE_SLACK 以下なら、左の境目は動かさない（左隣が無いときに、無い境目を動かさない）。
// 左隣は桁を読んで合わせるので、閉じる直前の桁に戻る。版は残りなので、境目の位置の 1 桁に満たない端数の分（herdr app の端末の桁はペインの
// px の切り捨て）で、閉じる直前と 1 桁違うことがある。版の桁は次に閉じたときに覚え直すだけで、左隣と元のペインの狙いには入らないので、
// 開き直しをくり返しても離れていかない。
// 版が閉じている間に利用者が左隣を手で広げた分は、閉じた版から受け取った分と区別できない（どちらも左隣が広がり、和も合う）ので、取り戻す。
//
// 1 桁の px は cellUnit の見込みから始め、動かすたびに測り直す（fitBorder）。
// gone の端末を出すペインが待っても無くならなかったとき（why "still-open"）、元の端末の桁を知らないとき（"no-src"）、新しい端末の桁が
// 半分の見込みに入らないとき（"no-new"。fitSplit と同じ）、元の端末の桁を読めないとき（"no-from"）は動かさない（半分のまま）。
// 割った直後の 2 つの端末とほかのペインの桁は、並べて読む（hc の往復を 1 回分にする）。
//
// diag（結果の diag と、記録の diag の行。本体は server の記録の split の行に写す）:
//   restore 狙い { new, from }、gone 待った結果（waitGone）、src、n1 割った後の新しい端末の桁、f1 割った後の元の端末の桁、ov、g、
//   got ほかのペインの { 端末: 受け取った桁 } と元のペインの file、sum 受け取った分の和、left_term 左隣とみた端末、left_target 左隣の狙い、
//   mode（"exact" か "ratio"）、from_target 真ん中の境目で狙った元の端末の桁、unit 最初の 1 桁の px と出どころ、
//   steps 動かした各回（moveBorder の 1 歩。border に "left" か "mid"。left の n は左隣の桁、mid の n は元の端末の桁）、left と mid 各境目の
//   fitBorder の why、f_end と l_end 合わせた後の元の端末と左隣の桁（左隣は動かしたときだけ）、n_est 合わせた後の新しい端末の桁の見積もり
//   （読まずに、割った直後の桁に左隣と元の端末から取った桁を足したもの。端数で 1 桁ずれうる）、learned 測った 1 桁の px（測れたとき）、
//   ms 段ごとの長さ { read 割った後の読み取り, left, mid }（waitGone の待ちと元の端末の読み直しは gone の ms と src_ms）、
//   why 終わり方（"done"、上の動かさない理由、"throw"）。
// 合わせた後の新しい端末の桁は、結果を書いた後に読み、mod の記録の split_end の行の n_end に書く（handle）。
async function fitRestore(on, req, src, from, fromTerm, newPane, newTerm, cur, gone) {
  const r = req?.restore;
  const V = Number(r?.new);
  const F = Number(r?.from);
  if (!Number.isInteger(V) || !Number.isInteger(F) || V <= 0 || F <= 0) return null;
  const diag = { restore: { new: V, from: F }, gone, src: null, n1: null, f1: null, ov: null, g: null, mode: null, unit: null, steps: [], why: null };
  const cellBefore = splitCell.w;
  try {
    if (gone?.state === "open") {
      diag.why = "still-open";
      return diag;
    }
    const total = src ? src.c : null;
    if (!(total > 0)) {
      diag.why = "no-src";
      return diag;
    }
    diag.src = total;
    const [lo, hi] = splitHalf(total);
    const seen = {};
    // ほかのペインは、画面に出ているものだけを見る（閉じた木などは数えない）。
    const others = Object.entries(r.others && typeof r.others === "object" ? r.others : {}).filter(
      ([t, c]) => typeof t === "string" && Number.isInteger(c) && c > 0 && paneShown(on, t) === true,
    );
    let t0 = Date.now();
    const [n1, f1, nows] = await Promise.all([
      readCells(on, newTerm, "c", cur, (n) => n >= lo && n <= hi && n < total, seen),
      readCells(on, fromTerm, "c", cur, (n) => n > 0 && n < total),
      Promise.all(others.map(([t]) => readCells(on, t, "c", cur, (n) => n > 0))),
    ]);
    diag.ms = { read: Date.now() - t0 };
    if (n1 == null) {
      diag.why = "no-new";
      diag.n1_seen = seen.last ?? null;
      return diag;
    }
    diag.n1 = n1;
    if (f1 == null) {
      diag.why = "no-from";
      return diag;
    }
    diag.f1 = f1;
    const ov = Math.max(0, total - n1 - f1);
    const g = V + F - (n1 + f1);
    diag.ov = ov;
    diag.g = g;
    // 閉じた版の幅を、どのペインがどれだけ受け取ったか。和が閉じた版の幅（new + ov）と合えば、画面の幅は変わっておらず、閉じた版の幅だけが渡った。
    const got = { file: total - F };
    let sum = total - F;
    let known = true;
    let left = null;
    others.forEach(([t, c], i) => {
      const n = nows[i];
      if (n == null) {
        known = false;
        return;
      }
      got[t] = n - c;
      sum += n - c;
      if (n - c < -RESTORE_SLACK) known = false;
      if (!left || n - c > left.got) left = { term: t, now: n, close: c, got: n - c };
    });
    diag.got = got;
    diag.sum = sum;
    const consistent = known && Math.abs(sum - (V + ov)) <= RESTORE_SLACK;
    const unit = cellUnit("w");
    diag.unit = { px: Math.round(unit.px * 100) / 100, from: unit.from };
    let u = unit.px;
    // learn は、この合わせで動かした px と動いた桁の和である（fitBorder が 1 桁の px を測り直すのに使う）。
    const learn = { px: 0, cells: 0 };
    // useF は、真ん中の境目で元のペインを from に合わせることを表す（偽なら、今の和を比で分ける）。
    let useF = g >= -RESTORE_SLACK && (g <= RESTORE_SLACK || consistent);
    t0 = Date.now();
    if (useF && g > RESTORE_SLACK) {
      // 左隣を閉じる直前の桁に戻す。取り戻すのは、足りない分 g（版の桁の端数の分 RESTORE_SLACK を許す）までにする（規則 1）。
      const take = Math.min(g + RESTORE_SLACK, left?.got ?? 0);
      if (take > RESTORE_SLACK) {
        const target = left.now - take;
        diag.left_term = left.term;
        diag.left_target = target;
        const lp = paneIdOf(on, left.term);
        const a = await fitBorder(on, cur, {
          term: left.term,
          axis: "c",
          now: left.now,
          target,
          // 左隣を広げる（戻す）向き: 左隣のペインの右の境目を右へ。左隣を狭める向き: 新しいペインの左の境目を左へ。
          grow: lp ? { pane: lp, label: "left", direction: "right", border: "left" } : null,
          shrink: { pane: newPane, label: "new", direction: "left", border: "left" },
          u,
          steps: diag.steps,
          learn,
          cautious: unit.from !== "split",
        });
        diag.left = a.why;
        u = a.u;
        diag.l_end = a.n;
        // 左隣を狙いまで狭められなかった（誤り、逆に動いた、桁が変わらない）ときは、和が戻らないので、真ん中の境目は比で分ける。
        // 狙いより狭めた（戻せなかった）ときは、規則 4 を守れていないことを記録に残す（fitBorder は戻す向きがあれば戻している）。
        if (!(a.why === "done" || a.why === "left" || a.why === "one-way")) useF = false;
        if (a.n < target) diag.left_below = true;
      } else {
        // 和は合うが、受け取ったほかのペインが無い（元のペインが受け取った）。左の境目は動かさない。
        useF = false;
      }
    }
    diag.ms.left = Date.now() - t0;
    diag.mode = useF ? "exact" : "ratio";
    let fromTarget = F;
    if (!useF) {
      const n = diag.steps.length > 0 ? await readCells(on, newTerm, "c", cur, (x) => x > 0) : n1;
      fromTarget = Math.max(1, Math.round((((n ?? n1) + f1) * F) / (V + F)));
    }
    diag.from_target = fromTarget;
    t0 = Date.now();
    const b = await fitBorder(on, cur, {
      term: fromTerm,
      axis: "c",
      now: f1,
      target: fromTarget,
      grow: { pane: from, label: "from", direction: "left", border: "mid" },
      shrink: { pane: newPane, label: "new", direction: "right", border: "mid" },
      u,
      steps: diag.steps,
      learn,
    });
    diag.ms.mid = Date.now() - t0;
    diag.mid = b.why;
    diag.f_end = b.n;
    // 合わせた後の版の桁の見積もり（割った直後の桁 + 左隣から取った桁 + 元のペインから取った桁）。本体の server は、開き直した版がすぐ
    // 閉じたときに、これと f_end を閉じる直前の幅として覚える（PR #739 の再レビューの必須 1）。版の桁は読まない（結果の前に hc を待たせない）。
    if (b.n != null) diag.n_est = n1 + (diag.l_end != null && left ? left.now - diag.l_end : 0) + (f1 - b.n);
    if (splitCell.w > 0 && splitCell.w !== cellBefore) diag.learned = Math.round(splitCell.w * 100) / 100;
    diag.why = "done";
    return diag;
  } catch (e) {
    diag.why = "throw";
    diag.error = errorText(e).slice(0, 200);
    return diag;
  }
}

// paneIdOf は、マシン on の端末 address を出すペインの ID を panes() から引いて返す。無いか読めなければ null を返す（fitRestore の左隣）。
// paneOf と違い、pane.focus でフォーカスを動かして探さない（左隣のペインを引くためにフォーカスを動かさない）。
function paneIdOf(on, address) {
  const names = on ? [`${on}/${address}`, address] : [address];
  try {
    const p = (panes() ?? []).find((x) => x && x.id && names.includes(x.terminal));
    return p ? p.id : null;
  } catch {
    return null;
  }
}

// resizePanes は、resize の依頼 req の panes（[{terminal, cells, now}]。左から右へ隣り合って並ぶ端末、本体が決めた狙いの桁、本体が
// 依頼を書く前に読んだ今の桁）の各端末のペインの幅を、並びの中の境目を動かして狙いの桁にする（#736。拡張機能の pane/resize）。
// 結果は { cells（動かした後に読んだ各端末の桁。読めなければ 0）, diag } で、端末を出すペインが無い、隣り合っていないなどで
// 合わせられなければ error も書く（隣り合っていないときと、panes の形が違うときは layout も真にする）。投げない。
//
// 境目 i（端末 i − 1 と端末 i の間）は、左の端末の桁を増やすなら {pane: 左, direction: right}、減らすなら {pane: 右, direction: left}
// で動かす（fitSplit の「動かす境目」の読み）。並びの外側の境目（最も左の端末の左と、最も右の端末の右）は動かさない。
// 境目 i を動かす桁 d（右へ正）は、左から境目 i までの端末の「狙い − 今」の和である（端末の位置は左端からの桁の和で決まるので、
// 境目の数え方に依らない）。動かす順は、左へ動かす境目を左から、右へ動かす境目を右から、にする（本体の tmux の層と同じ。途中で
// どのペインも狙いと今の桁の小さい方より狭くならない）。左へ動かす境目は左の端末を、右へ動かす境目は右の端末を読みながら合わせる
// （fitBorder。後から別の境目で動かない側を読むので、その端末は狙いの桁になる）。もう片方の端末は、動かした後に読み直す。
// 1 桁の px は cellUnit の見込みから始め、動かすたびに測り直す（fitBorder）。ペインの px の端数のため、読みながら合わせなかった端末は
// 狙いと 1 桁違うことがある。
//
// 指した相手でないペインの幅は、誤りで終わるときを含めて変えない（PR #743 のレビューの必須 1 へのオーケストレータの規則）。
// herdr app の panes() にはペインの位置と大きさが無く、隣り合っていることを動かす前に確かめる手段が無いので、次のようにする。
//   1. 最初に、panes() のほかのペイン（指した端末でない端末を出すもの）の桁を並べて読んで控える
//   2. 境目ごとに、先に 1〜2 桁ぶんだけ動かし（probe）、指した端末とほかの端末を並べて読み直す。herdr app は端末の桁を遅れて変える
//      ことがあり、端末ごとに遅れが違いうるので、境目の左右の 2 つの端末がどちらも変わるか、ほかの端末が変わるまで、readCells と同じ
//      上限（FIT_WAIT_MS、FIT_POLLS）で読み直してから決める（片側だけ変わった時点で決めない。PR #743 の再レビューの必須 1）。
//      左右の 2 つの端末だけが逆向きに変わっていれば、隣り合っているとみて残りを動かす。ほかの端末か、ほかの指した端末が変わった
//      （間に別のペインがある、上下に割った列をまたぐ、順が逆）か、どれも変わらなければ、動いた境目をその分だけ戻し、why "not-adjacent"
//      （layout）にする
//   3. 誤りで終わるとき（not-adjacent、pane.resize の誤り、逆に動いた、桁が変わらない）は、それまでに動かした境目を、逆の順に
//      動かした px の和だけ戻してから（abort）、指した端末とほかの端末が動かす前の桁に戻るのを同じ上限で待つ。戻らなければ、残った
//      差の分だけもう 1 回だけ戻し、それでも戻らなければ、誤りの文に "could not restore" と書く。2 の確かめの 1〜2 桁を戻すときも同じである
//
// diag（結果の diag と、記録の diag の行。本体は server の記録の resize の行に写す）:
//   target 狙いの桁、now 本体が読んだ今の桁、others 控えたほかのペインの数、ms_snap 控えるのにかかった長さ、unit 最初の 1 桁の px と出どころ、
//   order 動かした境目の順、borders 境目ごとの { i, d（動かす桁の見込み）, probe（{ px, grow と part（広がるはずの端末とその相手の変化）, strays
//   （変わったほかの端末） }）, watch（読みながら合わせた端末の添字）, why, l, r（動かした後の左と右の桁） }、
//   steps 動かした各回（moveBorder の 1 歩。border に境目の添字。確かめの歩は pane が probe- で、戻した歩は unprobe- と undo- で、もう 1 回戻した歩は reunprobe- と reundo- で始まる。
//   確かめの歩と戻した歩は、端末の桁を読まないので n が null）、
//   restored（誤りで戻したときに、動かす前の桁に戻ったか）、learned 測った 1 桁の px、cells 動かした後の各端末の桁、
//   ms 段ごとの長さ { move, read }、why 終わり方（"done"、"no-pane"、"error"、"wrong-way"、"unmeasured"、"not-adjacent"、"throw"）
async function resizePanes(on, req, cur) {
  const qual = (a) => (on ? `${on}/${a}` : a);
  const list = Array.isArray(req?.panes) ? req.panes : [];
  const valid = (p) => p && typeof p.terminal === "string" && p.terminal && Number.isInteger(p.cells) && p.cells > 0 && Number.isInteger(p.now) && p.now > 0;
  if (list.length < 2 || !list.every(valid)) return { error: "invalid panes", layout: true };
  const diag = { target: list.map((p) => p.cells), now: list.map((p) => p.now), unit: null, order: [], borders: [], steps: [], why: null };
  const cellBefore = splitCell.w;
  const t0 = Date.now();
  const readAll = async () => Promise.all(list.map((p) => readCells(on, p.terminal, "c", cur, (x) => x > 0).catch(() => null)));
  const finish = async (why, extra = {}) => {
    diag.why = why;
    const t1 = Date.now();
    const cells = (await readAll()).map((n) => n ?? 0);
    diag.cells = cells;
    diag.ms = { move: t1 - t0, read: Date.now() - t1 };
    if (splitCell.w > 0 && splitCell.w !== cellBefore) diag.learned = Math.round(splitCell.w * 100) / 100;
    record(cur, on, "diag", "resize", undefined, diag, extra.error);
    return { cells, diag, ...extra };
  };
  try {
    const ids = list.map((p) => paneIdOf(on, p.terminal));
    const missing = ids.findIndex((id) => !id);
    if (missing >= 0) {
      diag.why = "no-pane";
      record(cur, on, "diag", "resize", undefined, diag, undefined);
      return { error: `no pane shows terminal ${qual(list[missing].terminal)}`, diag };
    }
    const local = (a) => (on && typeof a === "string" && a.startsWith(`${on}/`) ? a.slice(on.length + 1) : a);
    const terms = list.map((p) => p.terminal);
    // others は、panes() の項目のうち、指した端末でない端末を出すペインである。どの境目を動かしても、これらの桁は変わってはならない。
    let all = [];
    try {
      all = panes() ?? [];
    } catch {
      all = [];
    }
    const others = (Array.isArray(all) ? all : [])
      .filter((x) => x && x.id && typeof x.terminal === "string" && !terms.includes(local(x.terminal)))
      .map((x) => ({ id: x.id, term: local(x.terminal) }));
    const readSome = async (ts) => Promise.all(ts.map((a) => readCells(on, a, "c", cur, (x) => x > 0).catch(() => null)));
    // expect は、ほかの端末の、動かす前の桁である（読めなかった端末は確かめない）。
    const tr = Date.now();
    const snap = await readSome(others.map((o) => o.term));
    const expect = new Map();
    others.forEach((o, k) => {
      if (snap[k] != null) expect.set(o.term, snap[k]);
    });
    diag.others = others.length;
    diag.ms_snap = Date.now() - tr;
    const unit = cellUnit("w");
    diag.unit = { px: Math.round(unit.px * 100) / 100, from: unit.from };
    let u = unit.px;
    const learn = { px: 0, cells: 0 };
    const w = list.map((p) => p.now);
    const orig = w.slice();
    const t = list.map((p) => p.cells);
    const growLeft = (i) => ({ pane: ids[i - 1], label: "left", direction: "right", border: i });
    const shrinkLeft = (i) => ({ pane: ids[i], label: "right", direction: "left", border: i });
    // net は、境目ごとの、右へ動かした px の和である（growLeft は正、shrinkLeft は負。元へ戻すときに使う）。
    const net = new Map();
    const addNet = (i, step, sign) => {
      if (!step.error) net.set(i, (net.get(i) ?? 0) + sign * step.px);
    };
    // moved は、動かした（確かめた）境目を、動かした順に並べたものである（元へ戻すときは逆の順に戻す）。
    const moved = [];
    // shift は、境目 i（1 から）を右へ動かす桁の見込みである。
    const shift = (i) => {
      let d = 0;
      for (let j = 0; j < i; j++) d += t[j] - w[j];
      return d;
    };
    // readState は、指した端末とほかの端末の今の桁を並べて読み、動かす前と違うほかの端末を changed に返す。
    const readState = async () => {
      const [ls, os] = await Promise.all([readSome(terms), readSome(others.map((o) => o.term))]);
      const changed = [];
      others.forEach((o, k) => {
        if (os[k] != null && expect.has(o.term) && os[k] !== expect.get(o.term)) changed.push({ ...o, now: os[k], d: os[k] - expect.get(o.term) });
      });
      return { ls, changed };
    };
    // waitState は、readState を、pred を満たすまで FIT_PAUSE_S 秒の sleep を挟んで FIT_WAIT_MS か FIT_POLLS 回まで読み直す
    // （readCells と同じ上限）。{ st（最後に読んだもの）, ok } を返す。herdr app は、境目を動かした後に端末の桁を遅れて変えることがあり
    // （#570。端末ごとに遅れが違うこともありうる）、1 回だけ読むと、隣り合っているのに片側だけ変わったように見える（PR #743 の再レビューの必須 1）。
    const waitState = async (pred) => {
      const deadline = Date.now() + FIT_WAIT_MS;
      let st = null;
      for (let k = 0; k < FIT_POLLS && (k === 0 || Date.now() < deadline); k++) {
        if (k > 0) {
          const opts = { timeout: HC_TIMEOUT_MS };
          if (on) opts.on = on;
          await exec("sleep", [FIT_PAUSE_S], opts).catch(() => {});
        }
        st = await readState();
        if (pred(st)) return { st, ok: true };
      }
      return { st, ok: false };
    };
    // resizeOnce は、境目を 1 回動かし（pane.resize）、記録の 1 歩を steps に足す。投げない。誤りの文を返す（無ければ null）。
    const resizeOnce = async (op, label, px) => {
      const step = { direction: op.direction, pane: label, px, border: op.border, n: null };
      const t1 = Date.now();
      try {
        await command("pane.resize", { direction: op.direction, pane: op.pane, px }, cur);
      } catch (e) {
        step.error = errorText(e).slice(0, 200);
      }
      step.ms = Date.now() - t1;
      diag.steps.push(step);
      return step.error ?? null;
    };
    // allBack は、指した端末が桁 want に、ほかの端末が動かす前の桁に戻ったかを返す。
    const allBack = (want) => (st) => st.ls.every((n, k) => n === want[k]) && st.changed.length === 0;
    // abort は、動かした境目を逆の順に、動かした px だけ戻してから、誤りの結果を返す（PR #743 のレビューの必須 1）。
    // 戻した後に、指した端末とほかの端末が動かす前の桁になるのを waitState で待つ。戻らなければ、境目ごとに残った桁の差を 1 桁の px で
    // 動かして、もう 1 回だけ戻す。それでも戻らなければ、誤りの文にそう書く（PR #743 の再レビューの必須 1 へのオーケストレータの規則）。
    const abort = async (why, error, layout) => {
      for (const i of moved.slice().reverse()) {
        const px = net.get(i) ?? 0;
        if (px === 0) continue;
        const op = px > 0 ? shrinkLeft(i) : growLeft(i);
        await resizeOnce(op, `undo-${op.label}`, Math.abs(px));
      }
      let r = await waitState(allBack(orig));
      if (!r.ok && r.st) {
        for (const i of moved.slice().reverse()) {
          // 境目 i の位置の、動かす前からのずれ（右へ正）。
          let off = 0;
          for (let j = 0; j < i; j++) off += (r.st.ls[j] ?? orig[j]) - orig[j];
          if (off === 0) continue;
          const op = off > 0 ? shrinkLeft(i) : growLeft(i);
          await resizeOnce(op, `reundo-${op.label}`, Math.max(1, Math.round(Math.abs(off) * u)));
        }
        r = await waitState(allBack(orig));
      }
      diag.restored = r.ok;
      if (!r.ok) {
        diag.after = { listed: r.st?.ls ?? null, others: (r.st?.changed ?? []).map((c) => ({ term: c.term, now: c.now })) };
        error += " (could not restore the widths before resizing)";
      }
      return await finish(why, { error, ...(layout ? { layout: true } : {}) });
    };
    const pair = (i) => `${qual(terms[i - 1])} | ${qual(terms[i])}`;
    // probe は、境目 i を d の向きへ 1〜2 桁ぶんだけ動かし、指した 2 つの端末（左と右）だけが逆向きに変わったかを確かめる
    // （PR #743 のレビューの必須 1）。間に別のペインがある、上下に割った列をまたぐ、順が逆、のどれでも、ほかの端末か、指した 2 つと
    // 違う端末が変わる。そのときは、動いた境目をその分だけ戻して { ok: false, why, error, layout } を返す。
    const probe = async (i, d, b) => {
      const cells = Math.min(Math.abs(d), 2);
      const px = Math.max(1, Math.round(cells * u));
      const way = d < 0 ? shrinkLeft(i) : growLeft(i);
      const back = d < 0 ? growLeft(i) : shrinkLeft(i);
      // grow は、動かし方で広がるはずの端末（d が正なら左、負なら右）の添字、part はその相手の添字である。
      const grow = d < 0 ? i : i - 1;
      const part = d < 0 ? i - 1 : i;
      const perr = await resizeOnce(way, `probe-${way.label}`, px);
      if (perr) return { ok: false, why: "error", error: `resize: border ${i} (${pair(i)}): ${perr}` };
      const before = w.slice();
      // evalState は、読んだ桁 st から、広がるはずの端末と相手の変化（dg、dp）と、ほかに変わった端末（strays）を返す。
      const evalState = (st) => {
        const dg = st.ls[grow] == null ? 0 : st.ls[grow] - before[grow];
        const dp = st.ls[part] == null ? 0 : st.ls[part] - before[part];
        // 指した端末のうち、この境目の 2 つでないものが変わったか（順が逆のときなど）。
        const listedOthers = st.ls
          .map((n, k) => ({ k, n }))
          .filter(({ k, n }) => k !== grow && k !== part && n != null && n !== before[k])
          .map(({ k, n }) => ({ id: ids[k], term: terms[k], now: n, d: n - before[k] }));
        return { dg, dp, strays: [...st.changed, ...listedOthers] };
      };
      // 境目の両側がどちらも変わるか、ほかの端末が変わるまで待ってから決める（片側だけ変わった時点で決めない。PR #743 の再レビューの必須 1）。
      const tp = Date.now();
      const wr = await waitState((st) => {
        const e = evalState(st);
        return (e.dg !== 0 && e.dp !== 0) || e.strays.length > 0;
      });
      const st = wr.st;
      const { dg, dp, strays } = evalState(st);
      b.probe = { px, grow: dg, part: dp, strays: strays.map((s) => ({ term: s.term, d: s.d })), ms: Date.now() - tp };
      if (dg > 0 && dp < 0 && strays.length === 0) {
        w[grow] = st.ls[grow];
        w[part] = st.ls[part];
        addNet(i, { px }, d < 0 ? -1 : 1);
        moved.push(i);
        learn.px += px;
        learn.cells += dg;
        if (learn.cells >= FIT_LEARN_MIN) {
          const v = learn.px / learn.cells;
          if (v >= CELL_W[0] && v <= CELL_W[1]) {
            u = v;
            splitCell.w = v;
          }
        }
        return { ok: true };
      }
      // 戻す。指した相手が逆向きに変わっていれば（境目は合っていて、上下に割った列をまたぐか、読みと逆に動いた）、同じ境目を逆の動かし方で戻す。
      // そうでなければ、動いたのは grow の端末と、その隣のほかの端末 y の境目なので、y を grow の側へ広げて戻す。
      // 動いた境目で grow の端末を狭める動かし方 shrinkG と、広げる動かし方 growG。
      let shrinkG = null;
      let growG = way;
      const wrongWay = dg < 0 && dp > 0 && strays.length === 0;
      if (wrongWay) {
        // 読みと逆に動いた。同じ境目のどちらの動かし方も逆に動くとみる。
        shrinkG = way;
        growG = back;
      } else if (dp !== 0 && Math.sign(dp) === -Math.sign(dg || -dp)) {
        shrinkG = back;
      } else {
        const y = strays.find((s) => (dg !== 0 ? Math.sign(s.d) === -Math.sign(dg) : s.d !== 0));
        if (y) shrinkG = { pane: y.id, label: "other", direction: way.direction === "right" ? "left" : "right", border: i };
      }
      let restored = dg === 0 && dp === 0 && strays.length === 0;
      if (shrinkG && !restored) {
        // 戻した後も、両側が動かす前の桁になるのを同じ待ち方で確かめる。戻らなければ、残った差の分だけもう 1 回だけ戻す。
        const first = dg >= 0 ? shrinkG : growG;
        await resizeOnce(first, `unprobe-${first.label}`, px);
        let r = await waitState(allBack(before));
        if (!r.ok && r.st && r.st.ls[grow] != null) {
          const off = r.st.ls[grow] - before[grow];
          const op = off > 0 ? shrinkG : growG;
          if (off !== 0) await resizeOnce(op, `reunprobe-${op.label}`, Math.max(1, Math.round(Math.abs(off) * u)));
          r = await waitState(allBack(before));
        }
        restored = r.ok;
      }
      b.probe.restored = restored;
      const tail = restored ? "" : " (could not restore the widths before resizing)";
      if (dg < 0 && dp > 0 && strays.length === 0) {
        return { ok: false, why: "wrong-way", error: `resize: border ${i} (${pair(i)}): wrong-way${tail}` };
      }
      return { ok: false, why: "not-adjacent", error: `terminals ${pair(i)} are not side by side${tail}`, layout: true };
    };
    const lefts = [];
    const rights = [];
    for (let i = 1; i < list.length; i++) {
      const d = shift(i);
      if (d < 0) lefts.push(i);
      else if (d > 0) rights.push(i);
    }
    const order = [...lefts, ...rights.reverse()];
    diag.order = order;
    for (const i of order) {
      let d = shift(i);
      const b = { i, d, watch: null, why: "close", l: null, r: null };
      diag.borders.push(b);
      if (d === 0) continue;
      // 先に 1〜2 桁ぶんだけ動かして、隣り合っていることを確かめる。確かめられなければ、動かした境目をすべて戻して断る。
      const p = await probe(i, d, b);
      if (!p.ok) {
        b.why = p.why;
        return await abort(p.why, p.error, p.layout);
      }
      d = shift(i);
      if (d === 0) {
        b.l = w[i - 1];
        b.r = w[i];
        continue;
      }
      const watch = d < 0 ? i - 1 : i;
      const other = watch === i ? i - 1 : i;
      b.watch = watch;
      const before = w[watch];
      const a = await fitBorder(on, cur, {
        term: terms[watch],
        axis: "c",
        now: w[watch],
        target: watch === i - 1 ? w[watch] + d : w[watch] - d,
        grow: watch === i - 1 ? growLeft(i) : shrinkLeft(i),
        shrink: watch === i - 1 ? shrinkLeft(i) : growLeft(i),
        u,
        steps: diag.steps,
        learn,
      });
      u = a.u;
      b.why = a.why;
      // fitBorder が足した歩を、境目の右へ動かした px に足す（元へ戻すため）。
      for (const s of diag.steps) {
        if (s.border === i && !s.counted && (s.pane === "left" || s.pane === "right")) {
          s.counted = true;
          addNet(i, s, s.pane === "left" ? 1 : -1);
        }
      }
      w[watch] = a.n;
      if (a.why === "error" || a.why === "wrong-way" || a.why === "unmeasured") {
        return await abort(a.why, `resize: border ${i} (${pair(i)}): ${a.why}`, false);
      }
      const r = await readCells(on, terms[other], "c", cur, (x) => x > 0 && (Math.abs(a.n - before) < 2 || x !== w[other])).catch(() => null);
      w[other] = r ?? w[other] - (a.n - before);
      b.l = w[i - 1];
      b.r = w[i];
    }
    return await finish("done");
  } catch (e) {
    diag.why = "throw";
    diag.error = errorText(e).slice(0, 200);
    return { error: `resize: ${diag.error}`, diag };
  }
}

// paneShown は、マシン on の端末 address を出すペインがあるかを返す（waitGone）。panes() の項目に terminal が 1 つも無いか、読めなければ
// 分からないので null を返す（paneGone と同じ読み）。
function paneShown(on, address) {
  const names = on ? [`${on}/${address}`, address] : [address];
  let list = [];
  try {
    list = panes() ?? [];
  } catch {
    return null;
  }
  if (!Array.isArray(list)) return null;
  const known = list.filter((x) => x && typeof x.terminal === "string");
  if (known.length === 0) return null;
  return known.some((x) => names.includes(x.terminal));
}

// waitGone は、restore の gone（前に開いた版のペインの端末。#735）を出すペインが無くなるまで、RESTORE_GONE_MS か RESTORE_GONE_POLLS 回まで
// 待つ。本体は、版の client が終わったのを見てから依頼を書くが、ペインが閉じるのはその後に端末が終わってからなので、閉じかけのペインの
// 隣で割らないためである。間は exec の sleep で取る（paneOf と同じ。sleep が無いマシンでは回数で止まる）。
// { state, ms } を返す。state は、"none" gone が無い、"gone" 無い（無くなった）、"open" 待っても残った、"unknown" panes() から分からない、
// のどれかである。投げない。
async function waitGone(on, address, cur) {
  if (typeof address !== "string" || address === "") return { state: "none", ms: 0 };
  const t0 = Date.now();
  for (let i = 0; i < RESTORE_GONE_POLLS; i++) {
    const shown = paneShown(on, address);
    if (shown === null) return { state: "unknown", ms: Date.now() - t0 };
    if (!shown) return { state: "gone", ms: Date.now() - t0 };
    if (Date.now() - t0 >= RESTORE_GONE_MS) break;
    const opts = { timeout: HC_TIMEOUT_MS };
    if (on) opts.on = on;
    await exec("sleep", [FOCUS_PAUSE_S], opts).catch(() => {});
  }
  const shown = paneShown(on, address);
  const ms = Date.now() - t0;
  if (shown === false) return { state: "gone", ms };
  record(cur, on, "diag", "waitGone", { terminal: address }, { ms }, undefined);
  return { state: shown === null ? "unknown" : "open", ms };
}

// openPopup は、マシン on の端末 address からの popup の依頼 req を処理する（#452）。
// 窓が既に開いていれば busy を返す。そうでなければ、先に席を取ってから（hc run を待つ間に別の依頼が割り込まない）、
// req.argv を hc run --bg で起動する。--no-parent は、起動した端末を元の端末の子（sub-agent）として扱わせず、元の端末の
// プログラムが終わっても道連れにしないため、--no-notify は元の端末へ知らせの文字を打ち込ませないため、--rm は終わった端末を
// hc ls から消して終わりに気づくためである。herdr.* のラベルを付けないので、端末はタブに取り込まれない。
// 起動した端末を窓の中のブロックに出す。キーボードを窓へ移す命令は呼ばない（下の注）。
// 端末は起動したときからラベルを持つので、席は窓を出したらすぐ見張れる（ready）。
async function openPopup(on, address, req, cur) {
  if (popupShown()) return { busy: true, error: "a vi-imitation popup is already open" };
  if (!Array.isArray(req.argv) || req.argv.length === 0) return { error: "popup: empty argv" };
  const tab = fromTab(on, address, req.id, cur);
  const seat = { on, from: address, id: req.id, terminal: null, overlay: null, tab, ready: false, lastFocus: "popup" };
  popups.add(seat);
  try {
    const args = ["run", "--bg", "--json", "--no-parent", "--no-notify", "--rm", "--label", `${POPUP}=${req.id}`];
    if (req.cwd) args.push("--cwd", req.cwd);
    args.push("--", ...req.argv);
    const out = await hcRun(args, on, cur);
    const started = JSON.parse(out);
    let term = started?.address;
    if (!term) throw new Error("hc run: no terminal address");
    if (on && term.startsWith(`${on}/`)) term = term.slice(on.length + 1);
    seat.terminal = term;
    seat.ready = true;
    const shown = await openWindow(seat, req, cur);
    // 窓に出す前の、起動したときの端末の桁と行（hc run の結果。#473）。
    if (shown.diag) {
      shown.diag = finishDiag(shown.diag, "run0", out);
      recordDiag(cur, shown.diag);
    }
    return shown;
  } catch (e) {
    popups.delete(seat);
    if (seat.terminal) await hcRun(["kill", seat.terminal], on, cur).catch(() => {});
    if (seat.overlay != null) closeOverlayQuietly(seat.overlay, cur);
    return { error: errorText(e) };
  }
}

// showPopup は、マシン on の端末 address からの popup_show の依頼 req を処理する（#459）。
// req.terminal は、本体が前もって hc run で起動した、画面に出していない端末（中で部品の client が待っている）である。
// openPopup と同じく、窓が既に開いていれば busy を返し、そうでなければ先に席を取ってから窓に出し、その後でその端末にラベル POPUP=<依頼の番号> を
// 付ける（watchPopups が端末の終わりに気づくため。無い端末なら誤りになり、開いた窓を閉じる）。hc run を待たないので、openPopup より早く窓に中身が出る。
// 窓を先に出すのは、依頼から窓が出るまでの hc の呼び出しを引き受けの印の 1 回だけにするためである（Windows から SSH 越しの hc の 1 回は 70〜80 ms。#459）。
// 窓を出してからラベルを付け終えるまでは、席の ready を立てないので、並んで動く探索の watchPopups はこの席を見ない（ラベルの無い間に窓を閉じ直さない。
// #467 までは番（exclusive）を持ったままにして守っていた）。
// 窓を出せなかったときは端末を終わらせない（本体が片付けて、openPopup の手順で開き直す）。
async function showPopup(on, address, req, cur) {
  if (popupShown()) return { busy: true, error: "a vi-imitation popup is already open" };
  const term = on && typeof req.terminal === "string" && req.terminal.startsWith(`${on}/`) ? req.terminal.slice(on.length + 1) : req.terminal;
  if (typeof term !== "string" || term === "") return { error: "popup_show: no terminal" };
  const tab = fromTab(on, address, req.id, cur);
  const seat = { on, from: address, id: req.id, terminal: null, overlay: null, tab, ready: false, lastFocus: "popup" };
  popups.add(seat);
  seat.terminal = term;
  try {
    const shown = await openWindow(seat, req, cur);
    if (shown.error) return shown;
    const out = await hcRun(["label", term, `${POPUP}=${req.id}`], on, cur);
    // ラベルを付ける間に帯の × か帯の close で席が空いた（端末は終わらせた）。窓は閉じているので、誤りだけ返す。
    if (!popups.has(seat)) return { error: "popup closed while opening" };
    seat.ready = true;
    // 窓の端末に印を付ける hc label は、書いた後の端末（桁と行を含む）を返す。窓を出した直後の窓の端末の桁と行として、1 桁と 1 行の画素を
    // 覚え（learnCell）、材料に足す（#473）。2026-11-30 のオーナーの記録では、この値は落ち着いた後の値（server の記録の component_size）と同じだった。
    const learn = learnCell(seat.px, out, seat.srcChanged);
    if (shown.diag) {
      shown.diag = finishDiag(shown.diag, "win0", out, { learn });
      recordDiag(cur, shown.diag);
    }
    return shown;
  } catch (e) {
    const closed = !popups.has(seat);
    popups.delete(seat);
    if (seat.overlay != null) closeOverlayQuietly(seat.overlay, cur);
    return { error: closed ? "popup closed while opening" : errorText(e) };
  }
}

// openWindow は、席 seat の端末（seat.terminal）を、端末の領域の中央の窓（決められなければ herdr app の窓全体の中央。popupPos）に出し、
// 結果 { terminal } を返す。出せなければ投げる（席の片付けは呼び出し側）。
// 席が窓を開いている途中に空いたら（帯の × か帯の close）、開いた窓を閉じて誤りを返す。
async function openWindow(seat, req, cur) {
  const on = seat.on;
  const term = seat.terminal;
  const qualTerm = on ? `${on}/${term}` : term;
  // 上に帯（この mod の写し。ドラッグの取っ手と閉じるボタン。窓が消えたら close で端末を終わらせる）、下に端末を置く（AGENTS.md の Windows の例）。
  // 窓の大きさとその材料は、窓を出す前に、hc を打たずに読めるものだけで決める（依頼から窓が出るまでの往復を増やさない）。
  const size = popupSize(seat, req);
  seat.px = { width: size.width, height: size.height };
  // 元の端末の桁と行が、この窓の引き受けで前に見た値から変わったか（文字の大きさを変えたか、ペインを割ったか、herdr app の窓を変えた）。
  seat.srcChanged = termSizes.get(sizeKey(seat.on, seat.from))?.changed === true;
  // 窓の置き場所（端末の領域の中央。#477）も、hc を打たず、待たずに読める値（layout()、settings()、前もって覚えた帯の大きさ）だけで決める。
  // 決める処理が投げても、at を渡さずに窓を開く（safeDiag と同じ考え方）。
  const pos = safeDiag(() => popupPos(size));
  // 材料を集める処理が投げても、決めた画素と決め方（sizeDiag）は残す。置き場所の材料（pos と tree）も、ほかの材料と別に包む。
  const diag = { ...safeDiag(() => sizeDiag(size)), ...safeDiag(() => popupDiag(seat, req, size)), ...safeDiag(() => posDiag(pos)) };
  const gen = ++windowGen;
  const spec = {
    kind: "window",
    width: size.width,
    height: size.height,
    ...(validAt(pos?.at) ? { at: { x: pos.at.x, y: pos.at.y } } : {}),
    layout: {
      type: "column",
      children: [
        { type: "block", size: { px: TITLE_PX }, content: { mod: MOD, props: { popup: req.id, title: "vi-imitation", gen } } },
        { type: "block", content: { terminal: qualTerm } },
      ],
    },
  };
  // 隠した窓を出し直すときは、この spec（大きさと位置）を番号だけ替えて使う（reshowPopup。#498）。
  seat.spec = spec;
  seat.gen = gen;
  try {
    seat.overlay = await openOverlay(spec);
  } catch (e) {
    record(cur, on, "overlay", "openOverlay", spec, undefined, errorText(e));
    throw e;
  }
  record(cur, on, "overlay", "openOverlay", spec, seat.overlay, undefined);
  if (!popups.has(seat)) {
    // openOverlay が戻る前に、帯の × か帯の close（窓が消えた）で席が空いた。端末は終わっているので、開いた窓も閉じる
    // （席の無い窓は、watchPopups も × も閉じない。PR #453 の再レビューの推奨 3）。
    closeOverlayQuietly(seat.overlay, cur);
    return { error: "popup closed while opening" };
  }
  // キーボードを窓の端末へ移す命令は呼ばない。AGENTS.md の pane.focus {terminal} は「レイアウトの端末のブロック、無ければモデルのペイン」を
  // 選ぶとあり、窓（openOverlay）の中のブロックは対象に書かれていない。2026-11-27 のオーナーの記録では、窓の端末へ pane.focus を呼ぶと、
  // run は null を返し、herdr app は「pane.focus failed」をトーストに出し、focused() は元の端末のままだった。
  // 窓の端末へは、利用者が窓を押せばキーボードが移る（AGENTS.md の「Clicking a terminal block focuses it too」）。
  // キーボードが元の端末に残っていても、中央のポップアップの部品は元の client のフォーカスのあるポップアップなので、元の端末で打ったキーで動く。
  return { terminal: term, diag };
}

// popupSize は、席 seat に依頼 req の窓を出すときの窓の大きさ（論理ピクセル）を決めて、{ width, height, why, cell, scr, clamp } を返す（#473）。
// hc を打たず、待たず、投げない（投げたら POPUP_SIZE にする）。
//
// herdr app の mod は画面の大きさを読めない（window() に大きさの項目が無い）ので、端末の桁と行と、1 桁と 1 行の画素の見積もりから求める。
//
//   1 桁と 1 行の画素   cell（learnCell）。軸ごとに「窓の画素 = 余り + 桁 × 1 桁」。測りが 1 つの間は余りを仮の値にし、窓の画素 W × H の
//                        窓の端末が c 桁 × r 行なら 1 桁は W / c、1 行は (H − TITLE_PX) / r。測りが 2 つそろえば、余りと 1 桁を両方求める
//   画面の桁と行         元の端末と、タブをまたいで桁と行を覚えている端末と、覚えた画面の桁と行（screenMem）の、幅と高さそれぞれの最大
//                        （screenCells。どのタブも同じ領域に描かれる前提）。ペインの並びは決められないので和は取らない。全画面のタブを
//                        見る前に左右に割った 116 × 68 しか見ていなければ、画面は 116 × 68 と見る（小さい側に倒す）
//   画面の画素           画面の桁 × 1 桁、画面の行 × 1 行
//   窓の画素             画面の画素 × 依頼の百分率を、上限（画面の画素 × SCREEN_FIT）で抑え、下限（POPUP_SIZE）で支える（小数は切り捨て）
//
// 見積もりのずれ: 測りが 1 つの間の 1 桁の見積もりは、窓の中の余白や枠を桁に割り振るので、本当の 1 桁より大きめになる（余白 p 画素なら
// p / c だけ。測りが 2 つそろって余りを求めれば、このずれは消える）。
// 大きめの 1 桁は画面の画素を大きめに見積もる。一方で、画面の桁と行はタブの外（帯、herdr app の脇の欄）を数えず、並びの分からない
// ときは小さい側に倒すので、そちらは小さめに見積もる。1 桁の見積もりが大きすぎる分は、依頼の百分率と上限で吸う。
// 窓がタブの領域に収まるのは、1 桁と 1 行の見積もりの大きすぎる割合が、幅 90% なら約 11%、
// 高さ 80% なら約 25%、百分率が 100 でも上限 SCREEN_FIT の約 5% までのときである（オーナーの記録の窓 960 × 600 と 116 × 30 では、
// 余白が 30 画素あっても約 3%）。
// 下限は上限より優先する（見積もった画面が小さいときは、PR #474 までと同じ 960 × 600 で開き、それより小さくしない）。
// 同じ画面の状態（見えている端末の桁と行が同じ）で、覚えた画面の桁と行が同じなら、何回開いても同じ大きさになる。1 桁と 1 行の見積もりは、
// 覚えた式の予想どおりの桁と行が入る間は保ち（learnCell）、窓を開いた後に窓の大きさを変え直さない。
// 覚えた値が古くなることは防ぎきれないので、古い値で開くのを、変化に気づく窓の 1 回に抑え、次の窓で直す（learnCell の probe と、
// 窓を出した後に同じタブの端末の桁と行を取り直す refreshTab）。
//
// why は、見積もりで決めたら "estimate"、POPUP_SIZE に落ちたら理由（"no-pct" 依頼の百分率が無い、"no-cell" 1 桁と 1 行をまだ覚えていない、
// "probe" 1 桁と 1 行を測り直す（learnCell）、"unstable" 測り直しが続いたので以後は測り直さない（learnCell）、"no-src" 元の端末の桁と行を知らない、"error" 投げた）である。clamp は、上限か下限に当たった向き（{ w: "max" | "min", h: … }）である。
function popupSize(seat, req) {
  const fixed = (why, more = {}) => ({ width: POPUP_SIZE.width, height: POPUP_SIZE.height, why, ...more });
  try {
    const pw = Number(req.width);
    const ph = Number(req.height);
    if (!(pw > 0 && pw <= 100 && ph > 0 && ph <= 100)) return fixed("no-pct");
    // 1 桁と 1 行を覚える前も、画面の桁と行は見積もって覚えておく（次の窓から使う）。
    const scr = screenCells(seat);
    if (!cell) return fixed("no-cell", scr ? { scr } : {});
    const cd = cellDiag();
    if (unstable) return fixed("unstable", scr ? { cell: cd, scr } : { cell: cd });
    if (probe) return fixed("probe", scr ? { cell: cd, scr } : { cell: cd });
    if (!scr) return fixed("no-src", { cell: cd });
    // 画面の画素は、画面の桁（行）× 1 桁（1 行）。窓の中の余りはタブの領域に無いので足さない。割り算を後にして、仮の余りの式で
    // POPUP_SIZE の窓で測ったのと同じ桁と行なら、その画素に戻るようにする（116 × 960 / 116 は 960）。
    const sw = (scr.c * cell.w.num) / cell.w.den;
    const sh = (scr.r * cell.h.num) / cell.h.den;
    const clamp = {};
    const fit = (screen, pct, min, k) => {
      let v = Math.floor((screen * pct) / 100);
      const max = Math.floor(screen * SCREEN_FIT);
      if (v > max) {
        v = max;
        clamp[k] = "max";
      }
      if (v < min) {
        v = min;
        clamp[k] = "min";
      }
      return v;
    };
    const width = fit(sw, pw, POPUP_SIZE.width, "w");
    const height = fit(sh, ph, POPUP_SIZE.height, "h");
    if (!Number.isFinite(width) || !Number.isFinite(height)) return fixed("error", { cell: cd });
    return { width, height, why: "estimate", cell: cd, scr: { ...scr, w: Math.floor(sw), h: Math.floor(sh) }, clamp };
  } catch {
    return fixed("error");
  }
}

// popupPos は、大きさ size（popupSize の結果）の窓を、レイアウトの端末の領域（content.tab が "active" のブロック）の中央に置く位置を決めて、
// { at, why, how, zoom, band, bands, ins, est, win, area, tree } を返す（#477）。hc を打たず、待たない。決められなければ at を null にし、
// why に理由を書く（窓は at を渡さずに開き、herdr app の窓全体の中央に出る。#477 より前と同じ）。
//
// 単位: AGENTS.md は、レイアウトの size.px を zoom 1 の大きさ（zoom を掛けて描く）、on_size_change の大きさとイベントの位置を window px
// （settings().zoom で割るとレイアウトの px）と書く。openOverlay の at は、同じ文書の例でイベントの位置（s.position）をそのまま渡すので、
// window px と読む。at を窓の左上の角と読むか中心と読むかは文書で決まらず、左上の角と読む（実物で確かめていない）。窓の width と height
// も window px と見て、レイアウトの px には zoom を掛けて混ぜる（zoom が 1 なら同じ）。
//
//   端末の領域を囲む固定の大きさ（ins）  根から端末の領域までの経路で、row なら左右、column なら上下の、見えている兄弟の size.px（min と
//                                          max で抑える）と、子の間の gap と divider の幅と、経路の上の節の padding を足す（insetsOf）。id の
//                                          名前には頼らないので、サイドバーを右に置いても、隠しても（hidden の兄弟は数えない）、畳んでも働く
//   herdr app の窓全体の大きさ（win）     軸ごとに、次の順で決める（how）
//     "band"      この mod の帯の根の要素の on_size_change の大きさ（bandPx）から、layout() の木の中の帯の位置をたどって根の大きさに戻す
//                 （outerOf）。帯が窓の全幅か端末の領域の幅かは実物で確かめていないが、木の中の位置から戻すので、どちらでも同じ値になる。
//                 帯の縦は、普通は伸びる兄弟と並ぶので決まらない
//     "estimate"  見積もった画面（popupSize の画面の桁と行 × 1 桁と 1 行。areaEstimate）を端末の領域の大きさと見て、ins を足す。
//                 見積もった画面が今の画面と分かるとき（scr.from が alone か split）だけ使い、覚えた最大（memory など）なら "stale" として
//                 その軸を決めない。帯の大きさが分かれば帯を優先する
//     "estimate-stale"  横が "band" のときの縦だけは、覚えた最大からの見積もりでも決める。y は端末の領域の上の端より上へ出さず、
//                 見積もった高さで中央に置いた y より下へ下げない（窓の上の帯を herdr app の窓の中に残す）
//   at                                    端末の領域の左上（ins の左と上）から、領域と窓の大きさの差の半分だけずらした位置を、窓全体に収める。
//                                         見積もりで決めた軸は、窓の遠い側の端が「見積もった画面 ÷ EST_SLACK」に収まるときだけ渡す
//   片方の軸だけ決まるときは at を渡さない。決まらない軸を herdr app の窓全体の中央にする値は、その軸の窓全体の大きさが要り、作れない。
//
// on_size_change の単位は、AGENTS.md の中で 2 通りに書かれている（Size の節は logical pixels、スクロールの節は window px で
// settings().zoom で割る）。後者に従う（zoom が 1 なら同じ値）。diag の pos.band と pos.zoom で実物の値から見分ける。
//
// at を渡さない場合（why）: "layout-throws" layout() が投げた、"layout-promise" layout() が Promise を返した（待たない）、"layout-shape"
// 根が節でない、"no-area" / "many-areas" 見えている端末の領域が 1 つでない、"flex-sibling" 経路の横に size.px の無い（伸びる）兄弟がある、
// "fixed-area" 経路の上の節自身が size.px を持つ（余りがどちらに付くか決まらない）、"stack-header" 経路の上の stack が見出しを持つ
// （高さが分からない）、"shape" 経路の上に row、column、stack 以外の入れ物がある、"no-size" 窓全体の幅か高さを決められない（1 桁と 1 行を
// まだ覚えていない最初の窓で、帯からも高さが決まらないとき）、"est-stale" 見積もった画面が覚えた最大などで今の画面と分からない、
// "est-margin" 見積もりで決めた軸で、窓の遠い側の端が見積もりの小さいほうの見込みを超える、"bad-area" 端末の領域が 0 以下か数でない、"too-big" 窓が herdr app の窓より
// 大きい、"bad-value" 位置が負か整数でない。投げたら（getter や Proxy、木が大きすぎる）safeDiag が { error } にする。
// 同じ状態（layout() の値、帯の大きさ、zoom、見積もった画面、窓の大きさ）なら、何回開いても同じ位置になる。
function popupPos(size) {
  const pos = { at: null, why: null, how: null };
  const fail = (why) => {
    pos.why = why;
    return pos;
  };
  try {
    const zoom = settings()?.zoom;
    pos.zoom = typeof zoom === "number" ? zoom : shapeOf(zoom);
  } catch (e) {
    pos.zoom = { error: errorText(e).slice(0, 100) };
  }
  const z = typeof pos.zoom === "number" && pos.zoom >= 0.5 && pos.zoom <= 3 ? pos.zoom : 1;
  pos.band = bandPx;
  let root;
  try {
    root = layout();
  } catch (e) {
    pos.error = errorText(e).slice(0, 200);
    return fail("layout-throws");
  }
  if (root && typeof root.then === "function") return fail("layout-promise");
  if (!isNode(root)) {
    pos.tree = shapeOf(root);
    return fail("layout-shape");
  }
  pos.tree = treeSummary(root);
  const areas = findPaths(root, (n) => n.content?.tab === "active");
  if (areas.length !== 1) return fail(areas.length === 0 ? "no-area" : "many-areas");
  const ins = insetsOf(areas[0]);
  if (typeof ins === "string") return fail(ins);
  pos.ins = ins;
  const est = areaEstimate(size);
  pos.est = est;
  let outer = { w: null, h: null };
  const bands = findPaths(root, (n) => n.content?.mod === MOD);
  pos.bands = bands.length;
  if (bands.length === 1 && bandPx) outer = outerOf(bands[0], bandPx.w / z, bandPx.h / z);
  const how = {};
  // 見積もった画面を今の端末の領域と見てよいのは、元の端末のタブから今の画面が決まったとき（ペインが 1 つのタブ alone か、2 つに割ったタブの
  // 並び split）だけである。覚えた最大（memory）などは今の領域より大きいことがあり、窓が herdr app の窓の外へ出る（PR #478 のレビューの必須 1）。
  const fresh = size?.scr?.from === "alone" || size?.scr?.from === "split";
  const axis = (k, fixed, e) => {
    const o = outer[k];
    if (o != null && Number.isFinite(o)) {
      how[k] = "band";
      return o * z;
    }
    if (e != null && Number.isFinite(e)) {
      if (!fresh) {
        // 横が帯の実測から決まったときは、縦は覚えた値の見積もりでも決める（"estimate-stale"。オーケストレータの裁定）。縦の固定の大きさは
        // 上と下で数十 px で、レビューのはみ出しは横の見積もり（サイドバーの状態が古い）で起きたものである。y は下の守りで抑える。
        if (k === "h" && how.w === "band") {
          how[k] = "estimate-stale";
          return fixed * z + e;
        }
        how[k] = "stale";
        return null;
      }
      how[k] = "estimate";
      return fixed * z + e;
    }
    how[k] = null;
    return null;
  };
  const winW = axis("w", ins.l + ins.r, est?.w);
  const winH = axis("h", ins.t + ins.b, est?.h);
  pos.how = how;
  const round = (v) => (v == null ? null : Math.round(v * 100) / 100);
  pos.win = { w: round(winW), h: round(winH) };
  if (winW == null || winH == null) return fail(how.w === "stale" || how.h === "stale" ? "est-stale" : "no-size");
  const areaW = winW - (ins.l + ins.r) * z;
  const areaH = winH - (ins.t + ins.b) * z;
  pos.area = { w: round(areaW), h: round(areaH) };
  if (!(Number.isFinite(areaW) && Number.isFinite(areaH) && areaW > 0 && areaH > 0)) return fail("bad-area");
  const staleH = how.h === "estimate-stale";
  if (!(size.width <= winW && (staleH || size.height <= winH))) return fail("too-big");
  const x = Math.min(Math.max(Math.round(ins.l * z + (areaW - size.width) / 2), 0), Math.floor(winW - size.width));
  // 縦が覚えた値の見積もりのときは、窓の上の帯（ドラッグの取っ手と閉じるボタン）が herdr app の窓の中に残るように、y を端末の領域の上の端
  // （ins.t。0 以上）より上へ出さず、見積もった高さで中央に置いた y より下へ下げない（覚えた高さが今より大きくても、位置を渡さないときと
  // 同じ程度までしか下へはみ出さない）。見積もった窓全体の高さは古いことがあるので、それに収める上限と est-margin は当てない。
  const top = ins.t * z;
  const y = staleH
    ? Math.round(Math.max(top, top + (areaH - size.height) / 2))
    : Math.min(Math.max(Math.round(ins.t * z + (areaH - size.height) / 2), 0), Math.floor(winH - size.height));
  // 見積もりで決めた軸は、窓の遠い側の端が、herdr app の窓の小さいほうの見込み（見積もった画面 ÷ EST_SLACK。layout() の固定の大きさが
  // 実物に無くても、herdr app の窓は端末の領域より小さくない）に収まるときだけ渡す。見積もりの 1 桁と 1 行の大きすぎる分と、layout() が
  // クリックで隠したサイドバーを映さない場合に、窓が外へ出ないためである（PR #478 のレビューの必須 1）。
  const far = { w: x + size.width, h: y + size.height };
  for (const k of ["w", "h"]) {
    if (how[k] === "estimate" && !(far[k] <= est[k] / EST_SLACK)) return fail("est-margin");
  }
  if (!validAt({ x, y })) return fail("bad-value");
  pos.at = { x, y };
  return pos;
}

// validAt は、at が openOverlay に渡せる位置（0 以上の整数の x と y）かを返す。投げない。
function validAt(at) {
  try {
    return !!at && Number.isInteger(at.x) && Number.isInteger(at.y) && at.x >= 0 && at.y >= 0;
  } catch {
    return false;
  }
}

// noteBand は、この mod の帯の根の要素の on_size_change の大きさ size（{ width, height }）を bandPx に覚える（popupPos）。投げない。
// 数でない値、0 以下の幅、負の高さは覚えない。高さの 0 は覚える（#619。帯のブロックを 0 px にしたレイアウトでも、横の材料に使う。
// 帯は普通は伸びる兄弟と縦に並ぶので、縦の材料にはならない）。
function noteBand(size) {
  try {
    const w = Number(size?.width);
    const h = Number(size?.height);
    if (Number.isFinite(w) && Number.isFinite(h) && w > 0 && h >= 0) bandPx = { w, h };
  } catch {
    // 読めない。
  }
}

// areaEstimate は、popupSize の結果 size の画面の桁と行（scr）と、覚えた 1 桁と 1 行（cell）から、端末の領域の画素の見積もり { w, h } を返す
// （popupPos の "estimate"）。popupSize が 960 × 600 に落ちた窓（probe、unstable）でも、画面の桁と行と 1 桁と 1 行があれば見積もる。
// 1 桁と 1 行をまだ覚えていなければ null を返す。
function areaEstimate(size) {
  const scr = size?.scr;
  if (!cell || !scr) return null;
  const c = Number(scr.c);
  const r = Number(scr.r);
  if (!(c > 0 && r > 0)) return null;
  return { w: Math.floor((c * cell.w.num) / cell.w.den), h: Math.floor((r * cell.h.num) / cell.h.den) };
}

// isNode は、v が layout() の木の節（type を持つオブジェクト）かを返す。
function isNode(v) {
  return !!v && typeof v === "object" && typeof v.type === "string";
}

// visibleKids は、節 n の子のうち、見えている（hidden でない）節を返す。
function visibleKids(n) {
  return Array.isArray(n.children) ? n.children.filter((c) => isNode(c) && c.hidden !== true) : [];
}

// shownKids は、節 n の子のうち、描かれている節を返す。stack は active の子だけ（active が無ければ最初の子）である。
function shownKids(n) {
  const kids = visibleKids(n);
  if (n.type !== "stack") return kids;
  return typeof n.active === "string" ? kids.filter((c) => c.id === n.active) : kids.slice(0, 1);
}

// findPaths は、根 root から、pred に当たる描かれている節までの経路（根から節までの配列）の一覧を返す。
// 深さが TREE_DEPTH か、たどった節が TREE_NODES を超えたら投げる。
function findPaths(root, pred) {
  const found = [];
  let count = 0;
  const walk = (node, path) => {
    if (++count > TREE_NODES || path.length > TREE_DEPTH) throw new Error("layout too large");
    if (!isNode(node) || node.hidden === true) return;
    const p = [...path, node];
    if (pred(node)) {
      found.push(p);
      return;
    }
    for (const c of shownKids(node)) walk(c, p);
  };
  walk(root, []);
  return found;
}

// fixedPx は、節 n の固定の大きさ（size.px を min と max で抑えたもの）を返す。size.px が無ければ（伸びる節）null を返す。
function fixedPx(n) {
  const px = n?.size?.px;
  if (typeof px !== "number" || !Number.isFinite(px) || px < 0) return null;
  let v = px;
  if (typeof n.min === "number" && v < n.min) v = n.min;
  if (typeof n.max === "number" && v > n.max) v = n.max;
  return v;
}

// padOf は、節 n の padding を { v, h }（縦と横の片側）で返す。無いか読めなければ 0 にする。
function padOf(n) {
  const ok = (v) => (typeof v === "number" && Number.isFinite(v) && v >= 0 ? v : 0);
  const p = n.padding;
  if (Array.isArray(p)) return { v: ok(p[0]), h: ok(p[1]) };
  return { v: ok(p), h: ok(p) };
}

// sepOf は、row か column の節 n の、子と子の間の幅（gap と divider の幅の和）を返す。
function sepOf(n) {
  const ok = (v) => (typeof v === "number" && Number.isFinite(v) && v >= 0 ? v : 0);
  return ok(n.gap) + (n.divider && typeof n.divider === "object" ? ok(n.divider.width) : 0);
}

// othersAlong は、row か column の節 p の、子 c の並ぶ向きの、c 以外の見えている子の固定の大きさと子の間の幅の和を、c の前と後ろに分けて
// { before, after } で返す。c 以外に size.px の無い子があれば null を返す。
function othersAlong(p, c) {
  const kids = visibleKids(p);
  const k = kids.indexOf(c);
  if (k < 0) return null;
  const sep = sepOf(p);
  let before = k * sep;
  let after = (kids.length - 1 - k) * sep;
  for (const [j, x] of kids.entries()) {
    if (j === k) continue;
    const px = fixedPx(x);
    if (px == null) return null;
    if (j < k) before += px;
    else after += px;
  }
  return { before, after };
}

// insetsOf は、根から端末の領域までの経路 path から、端末の領域を囲む固定の大きさ { l, r, t, b }（レイアウトの px）を返す（popupPos）。
// 決められなければ理由の文字列を返す。
function insetsOf(path) {
  const ins = { l: 0, r: 0, t: 0, b: 0 };
  for (let i = 0; i < path.length - 1; i++) {
    const p = path[i];
    const c = path[i + 1];
    const pad = padOf(p);
    ins.l += pad.h;
    ins.r += pad.h;
    ins.t += pad.v;
    ins.b += pad.v;
    if (p.type === "stack") {
      if (p.header) return "stack-header";
      continue;
    }
    if (p.type !== "row" && p.type !== "column") return "shape";
    if (fixedPx(c) != null) return "fixed-area";
    const o = othersAlong(p, c);
    if (!o) return "flex-sibling";
    if (p.type === "row") {
      ins.l += o.before;
      ins.r += o.after;
    } else {
      ins.t += o.before;
      ins.b += o.after;
    }
  }
  return ins;
}

// outerOf は、根から帯までの経路 path と、帯の大きさ w × h（レイアウトの px）から、根の大きさ { w, h } を返す（popupPos の "band"）。
// 帯から根へ上りながら、並ぶ向きには兄弟の固定の大きさと子の間の幅を、両方の向きに padding を足す。並ぶ向きに伸びる兄弟があるか、
// 見出しのある stack の高さは決まらないので、その軸を null にする。
function outerOf(path, w, h) {
  let ow = Number.isFinite(w) ? w : null;
  let oh = Number.isFinite(h) ? h : null;
  for (let i = path.length - 1; i > 0; i--) {
    const c = path[i];
    const p = path[i - 1];
    if (p.type === "row" || p.type === "column") {
      const o = othersAlong(p, c);
      const along = o ? o.before + o.after : null;
      if (p.type === "row") ow = ow == null || along == null ? null : ow + along;
      else oh = oh == null || along == null ? null : oh + along;
    } else if (p.type === "stack") {
      if (p.header) oh = null;
    } else {
      return { w: null, h: null };
    }
    const pad = padOf(p);
    if (ow != null) ow += 2 * pad.h;
    if (oh != null) oh += 2 * pad.v;
  }
  return { w: ow, h: oh };
}

// treeSummary は、layout() の木 root を、材料に書く短い文字列にする（popupPos の tree）。節ごとに「id:type」と、size（px か weight）、
// hidden、content の種類（tab、mod=<名前>、terminal、agent）を書き、子を [] で囲んで ; で区切る。深さと節の数は TREE_DEPTH と TREE_NODES
// までにする（長さは材料に書くときに capDiag で抑える）。
function treeSummary(root) {
  let count = 0;
  const short = (v, n) => (typeof v === "string" ? v.slice(0, n) : "");
  const one = (n, depth) => {
    if (++count > TREE_NODES) return "…";
    if (!isNode(n)) return "?";
    let s = `${short(n.id, 24)}:${short(n.type, 8)}`;
    const size = n.size && typeof n.size === "object" ? n.size : null;
    if (typeof size?.px === "number") s += `,${size.px}px`;
    else if (typeof size?.weight === "number") s += `,w${size.weight}`;
    if (n.hidden === true) s += ",hidden";
    const c = n.content && typeof n.content === "object" ? n.content : null;
    if (c) {
      if (c.tab !== undefined) s += ",tab";
      else if (typeof c.mod === "string") s += `,mod=${short(c.mod, 24)}`;
      else if (c.terminal !== undefined) s += ",terminal";
      else if (c.agent !== undefined) s += ",agent";
      else s += ",content";
    }
    if (Array.isArray(n.children)) {
      s += depth >= TREE_DEPTH ? `[${n.children.length}]` : `[${n.children.map((x) => one(x, depth + 1)).join(";")}]`;
    }
    return s;
  };
  return one(root, 0);
}

// posDiag は、popupPos の結果 pos を、材料の pos（木の要約を除いたもの）と tree の項目にして返す。
function posDiag(pos) {
  const { tree, ...rest } = pos ?? {};
  const out = { pos: capDiag(rest) };
  if (tree !== undefined) out.tree = capDiag(tree);
  return out;
}

// screenCells は、席 seat の元の端末のある画面の大きさ（桁と行）を見積もって { c, r, n, from, drop } を返す（popupSize の「画面の桁と行」）。
// 元の端末の桁と行を知らなければ null を返す。
//
// 前提: herdr app のどのタブも同じ領域に描かれる（タブを替えても、タブの領域の画素は同じ）。この前提は実物で確かめていない（#473）。
// この前提に立ち、タブをまたいでこれまでに見た端末の桁と行の最大を、画面の桁と行として覚える（screenMem）。割ったタブから開いても、
// 前に全画面のタブを見ていれば、全画面から開いたときと同じ大きさの窓になる（割ったタブの相手のペインの桁と行を mod が知らなくてもよい）。
//
// 求め方（上から順に）:
//   1. window() の maximized と fullscreen が、覚えたときと違えば、覚えた値を捨てる（drop "mode"。herdr app の窓の大きさが変わった）
//   2. 元の端末のタブに panes() の項目が元の端末の 1 つしか無ければ、元の端末の桁と行がそのまま画面の桁と行なので、それを覚えて返す
//      （from "alone"。覚えた値より小さくても大きくても置き換える。画面が小さくなったと分かる材料）
//   3. 元の端末のタブのペインが 2 つで、もう 1 つのペインの桁と行も分かり、並び（左右か上下か）が決まれば（splitLayout）、タブの領域は
//      2 つの和である。覚えた値と境目の分（SPLIT_SLACK）しか違わなければ覚えた値を保ち（from "memory"）、違えばいまの値で置き換える
//      （from "split"。herdr app の窓を横だけか縦だけ小さくしたとき）。もう 1 つのペインの桁と行は、窓を出した後に取り直す（refreshTab）
//      ので、herdr app の窓を変えた後に古い値で開くのは 1 回である。並びが決まらず、元の端末の桁と行が覚えた値より幅も高さも小さければ、
//      覚えた値を捨てる（drop "shrunk"。2 つに割ったタブでは、どちらのペインも幅か高さのどちらかが画面と同じなので、両方が小さいのは画面が
//      小さくなったときである）。3 つ以上に割ったタブでは決められないので捨てない（窓を出した後の切り詰めで気づく。learnCell）
//   4. 元の端末の桁と行と、panes() にある端末のうち桁と行を覚えているもの（タブをまたぐ。いずれかの端末の桁と行が変わったと分かった後
//      （sizeChanged）に見たものだけ）と、覚えた値の、幅と高さそれぞれの最大を取り、覚えて返す。覚えた値が無ければ、見えている端末だけの
//      最大になる（ペインの並びは決められないので和は取らない。小さい側に倒す。全画面を 1 回見た後は、その大きさに上がる）
//
// 覚えた値は、上の 1〜3 と、窓が herdr app に切り詰められたとき（learnCell の "truncated"）に捨てる。どの場合にも当たらない古い値
// （3 つ以上に割ったタブだけを使っている間に、maximized と fullscreen を変えずに herdr app の窓を小さくした）は、次の窓を 1 回切り詰め
// させてから捨てる。同じ画面の状態で、覚えた値が同じなら、何回開いても同じ桁と行を返す。panes() が投げたり形が違ったりすれば、
// 2 と 3 を飛ばし、元の端末と覚えた値だけで見積もる。
function screenCells(seat) {
  const on = seat.on;
  const src = termSizes.get(sizeKey(on, seat.from));
  if (!src) return null;
  const mode = windowMode();
  let drop = null;
  if (screenMem && screenMem.mode !== mode) {
    screenMem = null;
    drop = "mode";
  }
  let list = [];
  try {
    list = panes();
    if (!Array.isArray(list)) list = [];
  } catch {
    list = [];
  }
  const names = on ? [`${on}/${seat.from}`, seat.from] : [seat.from];
  const item = (p) => {
    try {
      return p && typeof p.terminal === "string" ? { terminal: p.terminal, tab: p.tab } : null;
    } catch {
      return null;
    }
  };
  const items = list.map(item).filter((p) => p);
  const mine = items.find((p) => names.includes(p.terminal));
  if (mine && mine.tab != null) {
    const inTab = items.filter((p) => p.tab === mine.tab).length;
    if (inTab === 1) {
      screenMem = { c: src.c, r: src.r, mode };
      return { c: src.c, r: src.r, n: 1, from: "alone", drop };
    }
    if (inTab === 2) {
      const lay = splitLayout(src, items.find((p) => p !== mine && p.tab === mine.tab), on);
      if (lay) {
        // 並びが決まった。覚えた値と境目の分しか違わなければ、覚えた値を保つ（全画面と同じ大きさで開く）。違えば、いまの値を優先する。
        if (screenMem && Math.abs(screenMem.c - lay.c) <= SPLIT_SLACK && Math.abs(screenMem.r - lay.r) <= SPLIT_SLACK) {
          screenMem = { ...screenMem, mode };
          return { c: screenMem.c, r: screenMem.r, n: 2, from: "memory", drop };
        }
        screenMem = { c: lay.c, r: lay.r, mode };
        return { c: lay.c, r: lay.r, n: 2, from: "split", drop };
      }
      if (screenMem && src.c < screenMem.c - 1 && src.r < screenMem.r - 1) {
        screenMem = null;
        drop = "shrunk";
      }
    }
  }
  let c = src.c;
  let r = src.r;
  let n = 1;
  for (const p of items) {
    if (p === mine) continue;
    const s = termSizes.get(sizeKey(on, p.terminal));
    if (!s || s.seq < sizeChanged) continue;
    c = Math.max(c, s.c);
    r = Math.max(r, s.r);
    n++;
  }
  const from = screenMem && screenMem.c >= c && screenMem.r >= r ? "memory" : "seen";
  if (screenMem) {
    c = Math.max(c, screenMem.c);
    r = Math.max(r, screenMem.r);
  }
  screenMem = { c, r, mode };
  return { c, r, n, from, drop };
}

// refreshTab は、マシン on の端末 address（窓を頼んだ元の端末）と同じタブにある、ほかのペインの端末（同じマシンのもの、REFRESH_MAX まで）の
// 桁と行を hc get で取り直して覚える（noteSize）。次の窓の見積もり（splitLayout）で、もう 1 つのペインの今の桁と行を使うためである。
// 窓を出して結果を書いた後に呼び、待たない（窓が出るまでの経路に hc の往復を足さず、次の依頼の引き受けを遅らせない。呼び出しは並んで動き、
// 番を持たない）。2 つに割ったタブなら hc get は 1 回である。端末が vi-imitation でなくても hc get は桁と行を返す見込みだが、実物では
// 確かめていない（返さなければ覚えず、その端末の桁と行は分からないまま）。どこで失敗しても何も止めない。
function refreshTab(on, address) {
  (async () => {
    let list = [];
    try {
      list = panes();
      if (!Array.isArray(list)) return;
    } catch {
      return;
    }
    const names = on ? [`${on}/${address}`, address] : [address];
    const items = [];
    for (const p of list) {
      try {
        if (p && typeof p.terminal === "string") items.push({ terminal: p.terminal, tab: p.tab });
      } catch {
        // 読めない項目は飛ばす。
      }
    }
    const mine = items.find((p) => names.includes(p.terminal));
    if (!mine || mine.tab == null) return;
    const local = (t) => {
      if (on) return t.startsWith(`${on}/`) ? t.slice(on.length + 1) : null;
      return t.includes("/") ? null : t;
    };
    const targets = items
      .filter((p) => p !== mine && p.tab === mine.tab)
      .map((p) => local(p.terminal))
      .filter((t) => t)
      .slice(0, REFRESH_MAX);
    const cur = { on, id: null, op: "refresh", from: address };
    await Promise.all(
      targets.map(async (t) => {
        try {
          noteSize(on, t, await hcRun(["get", t, "--json"], on, cur));
        } catch {
          // 取り直せない。次の窓は覚えている値で見積もる。
        }
      }),
    );
  })().catch(() => {});
}

// splitLayout は、2 つに割ったタブの元の端末の桁と行 src と、もう 1 つのペインの項目 other から、タブの領域の桁と行 { c, r } を求める。
// 決められなければ null を返す。other の桁と行は、mod が覚えていて（依頼を書いたか、窓を出した後の refreshTab で取り直した）、
// いずれかの端末の桁と行が変わったと分かった後（sizeChanged）に見たものだけを使う。
// 行が同じで桁が違えば左右（桁は和）、桁が同じで行が違えば上下（行は和）。2 つに割ったタブでは、左右なら行が、上下なら桁が
// 両方のペインで同じになるためである。桁も行も同じ（半分ずつに割った）ときは、覚えた画面の桁と行で決める（行が覚えた値と同じで桁が
// 覚えた値より小さければ左右、桁が同じで行が小さければ上下）。覚えた値が無ければ決めない（小さい側に倒す）。
// 境目の 1 桁か 1 行は和に入らないので、和は画面より少し小さい（小さい側）。
function splitLayout(src, other, on) {
  if (!other) return null;
  const s = termSizes.get(sizeKey(on, other.terminal));
  if (!s || s.seq < sizeChanged) return null;
  const near = (a, b) => Math.abs(a - b) <= 1;
  const lr = { c: src.c + s.c, r: Math.max(src.r, s.r) };
  const ud = { c: Math.max(src.c, s.c), r: src.r + s.r };
  // 左右に割った 2 つのペインは、どちらもタブの高さいっぱいなので行がちょうど同じになる（上下も桁で同じ）。差 1 は、上下に割った
  // 33 行と 34 行のように、割った向きの側で起きるので、同じと見ない。
  const sameR = src.r === s.r;
  const sameC = src.c === s.c;
  if (sameR && !sameC) return lr;
  if (sameC && !sameR) return ud;
  // 半分ずつ: 覚えた値が、元の端末と同じ向きで同じ大きさ、もう一方の向きで大きいときだけ決める（覚えた値が、この 2 つのペインから
  // 小さい側に倒して決めたものなら、決めない）。
  if (sameR && sameC && screenMem) {
    if (near(src.r, screenMem.r) && screenMem.c > src.c + 1) return lr;
    if (near(src.c, screenMem.c) && screenMem.r > src.r + 1) return ud;
  }
  return null;
}

// windowMode は、window() の maximized と fullscreen を 1 つの文字列にして返す（screenCells が覚えた値を捨てるかを決める）。読めなければ "?" を返す。
function windowMode() {
  try {
    const w = appWindow();
    return `${w?.maximized === true}/${w?.fullscreen === true}`;
  } catch {
    return "?";
  }
}

// learnCell は、窓の画素 px（{ width, height }）の窓の端末が、hc の出力 out（端末の JSON）の桁と行だったことから、窓の画素と桁と行の関係を
// 覚え、どうしたかを返す。投げない。
//
// 式: 軸ごとに「窓の画素 = a + 桁（行）× 1 桁（1 行）」と置く。a は窓の中で端末に使われない余り（横は左右の余白、縦は帯と上下の余白）である。
// 測りが POPUP_SIZE の窓の 1 つだけの間は、a を仮の値（横 0、縦は帯の TITLE_PX）にして 1 桁と 1 行を求める（defaultAxis）。
// 見積もりで開いた窓（POPUP_SIZE より大きい）でも測れたら、2 つの測りから a と 1 桁（1 行）を求める（fitAxis。1 桁 =（画素の差）÷（桁の差））。
// 仮の a のまま 1 回の測りで求めると、本当の余りが大きいとき、小さい窓と大きい窓で 1 桁の見積もりが違う割合でずれ、測り直しを繰り返す
// （PR #475 の再レビューの必須。1 行 16 px で縦の余りが 85 px のとき、960 × 600 と大きい窓が交互に出た）。
//
//   "learned"     初めて覚えた（仮の a の式）
//   "kept"        覚えた式で予想した桁と行と、測った桁と行の比が FIT_TOL に収まった（同じ状態で開き続ける間はこれになり、窓の大きさが揺れない）
//   "fitted"      予想が FIT_TOL を外れたので、POPUP_SIZE の窓の測りとこの測りの 2 つから式を求め直した（a が 0〜PAD_MAX、1 桁と 1 行が
//                 ありうる範囲のときだけ。外れる値は、切り詰められた測りや文字の大きさが変わった後の測りが混ざったもので、採らない）。
//                 予想とのずれが FIT_MAX を超えるときと、元の端末の桁と行がこの窓の引き受けで変わったとき（noFit。文字の大きさを変えると、
//                 元の端末の桁と行も変わる）は求め直さない（文字の大きさが変わる前の測りと後の測りを混ぜた式にしない）
//   "relearned"   POPUP_SIZE の窓で測った桁と行が覚えた値と違う（文字の大きさを変えた）ので、仮の a の式で覚え直した
//   "shrunk"      見積もりで開いた窓に、予想より CELL_TOL を超えて多くの桁か行が入り、式を求め直せない（文字を小さくした）。
//                 次の窓を POPUP_SIZE で開いて測り直す（probe）
//   "truncated"   見積もりで開いた窓に、予想より CELL_TOL を超えて少ない桁か行しか入らず、式を求め直せない（herdr app に切り詰められたか、
//                 文字を大きくした）。覚えた画面の桁と行と、それまでに見たほかの端末の桁と行を捨て、式は POPUP_SIZE の測りの仮の a の式に戻し
//                 （切り詰めた測りで求めた式を残さない）、次の窓を POPUP_SIZE で開いて測り直す
//   "unstable"    shrunk か truncated が、間に kept を挟まずに PROBE_MAX 回続いた。以後は測り直さず、mod を読み込み直すまで POPUP_SIZE で開く
//   "implausible" ありえない値（窓に合わせる前の 200 × 120 など）なので使わなかった。"no-size" 桁と行が読めなかった。"error" 投げた
//
// 古い式で開くのは、変化に気づいた窓の 1 回で、次の POPUP_SIZE の窓で測り直し、その次から測り直した式で開く。測りが 2 つそろって式を
// 求め直した次の窓は大きさが変わる（mod を読み込んでから 3 回目の窓）が、その後は同じ状態なら変わらない。
function learnCell(px, out, noFit = false) {
  try {
    const t = terminalSize(out);
    if (!px || !t) return "no-size";
    const P = { w: px.width, h: px.height };
    const N = { w: t.c, h: t.r };
    const within = (v, [lo, hi]) => v >= lo && v <= hi;
    const rw = P.w / N.w;
    const rh = (P.h - TITLE_PX) / N.h;
    if (!within(rw, CELL_W) || !within(rh, CELL_H) || !within(rh / rw, CELL_RATIO)) return "implausible";
    const fresh = () => ({ w: defaultAxis(P.w, N.w, 0), h: defaultAxis(P.h, N.h, TITLE_PX) });
    if (!cell) {
      cell = fresh();
      probe = false;
      return "learned";
    }
    const atProbe = P.w === POPUP_SIZE.width && P.h === POPUP_SIZE.height;
    if (atProbe) {
      probe = false;
      if (Math.abs(N.w - cell.w.n0) <= 1 && Math.abs(N.h - cell.h.n0) <= 1) return "kept";
      cell = fresh();
      return "relearned";
    }
    const next = { ...cell };
    let how = "kept";
    let off = null;
    for (const k of ["w", "h"]) {
      const ax = cell[k];
      const pred = ((P[k] - ax.a) * ax.den) / ax.num;
      if (Math.abs(N[k] - pred) <= pred * (FIT_TOL - 1)) continue;
      const ratio = Math.max(N[k] / pred, pred / N[k]);
      const f = ratio <= FIT_MAX && !noFit ? fitAxis(ax, P[k], N[k], k === "w" ? CELL_W : CELL_H) : null;
      if (f) {
        next[k] = f;
        how = "fitted";
        continue;
      }
      if (N[k] * CELL_TOL < pred) off = "truncated";
      else if (N[k] > pred * CELL_TOL && off !== "truncated") off = "shrunk";
    }
    if (!off) {
      // 求め直した 1 桁と 1 行の比も、ありうる範囲に収める。
      const u = (ax) => ax.num / ax.den;
      if (how === "fitted" && !within(u(next.h) / u(next.w), CELL_RATIO)) {
        off = "truncated";
      } else {
        cell = next;
        if (how === "kept") probeRun = 0;
        return how;
      }
    }
    if (off === "truncated") {
      screenMem = null;
      sizeChanged = ++sizeSeq;
      cell = { w: defaultAxis(cell.w.p0, cell.w.n0, 0), h: defaultAxis(cell.h.p0, cell.h.n0, TITLE_PX) };
    }
    probe = true;
    if (++probeRun >= PROBE_MAX) {
      unstable = true;
      return "unstable";
    }
    return off;
  } catch {
    return "error";
  }
}

// defaultAxis は、POPUP_SIZE の窓の 1 つの測り（画素 p、桁か行 n）から、余りを仮の a0 にした式の軸を返す（learnCell）。
function defaultAxis(p, n, a0) {
  return { p0: p, n0: n, a: a0, num: p - a0, den: n, fit: false };
}

// fitAxis は、軸 ax の POPUP_SIZE の窓の測り（ax.p0、ax.n0）と、もう 1 つの測り（画素 p、桁か行 n）から、余り a と 1 桁（1 行）を求めた軸を返す。
// 桁の差が FIT_MIN より小さい、1 桁が range の外、a が 0〜PAD_MAX の外なら、null を返す（learnCell）。
function fitAxis(ax, p, n, range) {
  const den = n - ax.n0;
  const num = p - ax.p0;
  if (Math.abs(den) < FIT_MIN || num <= 0 || den <= 0) return null;
  const u = num / den;
  const a = ax.p0 - ax.n0 * u;
  if (u < range[0] || u > range[1] || a < 0 || a > PAD_MAX) return null;
  return { p0: ax.p0, n0: ax.n0, a, num, den, fit: true };
}

// cellDiag は、覚えている式を、材料に書く形（小数 2 桁）で返す。覚えていなければ null を返す。
// w と h が 1 桁と 1 行の画素、a が余り（横、縦）、fit が 2 つの測りから求めたか（横、縦）、n0 が POPUP_SIZE の窓の桁と行である。
function cellDiag() {
  if (!cell) return null;
  const round = (v) => Math.round(v * 100) / 100;
  return {
    w: round(cell.w.num / cell.w.den),
    h: round(cell.h.num / cell.h.den),
    a: [round(cell.w.a), round(cell.h.a)],
    fit: [cell.w.fit, cell.h.fit],
    n0: [cell.w.n0, cell.h.n0],
    run: probeRun,
  };
}

// popupDiag は、席 seat に依頼 req の窓を出す前に、窓の大きさの材料を集めて返す（#473）。hc を打たず、待たない。size は popupSize の結果である。
// 結果の diag（本体が herdr-app-server.log の opened の行に写す）と、mod の記録の diag の行に残す。
//
//   px     窓の大きさ（openOverlay に渡す論理ピクセル）
//   size   窓の大きさの決め方（popupSize の why、cell、scr、clamp）
//   pct    依頼の百分率（幅、高さ）
//   win    window() の返した値の形（shapeOf）。投げたら { error }
//   focused  focused() の値の形
//   panes  panes() の項目の数と、最初の項目の形
//   src    元の端末の桁と行（引き受けの hc label の結果。termSizes）
//   tab    panes() の項目のうち、元の端末と同じタブにあるか分からない項目も含め、桁と行を覚えている端末の { t, c, r }（6 つまで）
//   win0   窓を出した直後の、窓の端末の桁と行（popup_show の、窓の端末に印を付ける hc label の結果。showPopup が足す）
//   run0   popup で起動したときの端末の桁と行（hc run の結果。openPopup が足す）
//   pos    窓の置き場所の決め方（popupPos の結果から tree を除いたもの。openWindow が posDiag で足す。#477）
//   tree   layout() の木の要約（popupPos の treeSummary。openWindow が posDiag で足す）
//
// window() の返す値の形は、AGENTS.md には buttons と visible しか書かれておらず、大きさの項目は herdr.d.ts にあるか分からない（#473 の時点で
// 手元に herdr.d.ts が無い）。
function popupDiag(seat, req, size) {
  const on = seat.on;
  const read = (f) => {
    try {
      return shapeOf(f());
    } catch (e) {
      return { error: errorText(e).slice(0, 200) };
    }
  };
  let list = [];
  try {
    list = panes() ?? [];
  } catch {
    list = [];
  }
  if (!Array.isArray(list)) list = [];
  const tab = [];
  for (const p of list) {
    if (tab.length >= 6 || typeof p?.terminal !== "string") continue;
    const s = termSizes.get(sizeKey(on, p.terminal));
    if (s) tab.push({ t: p.terminal, c: s.c, r: s.r });
  }
  const src = termSizes.get(sizeKey(on, seat.from));
  return {
    ...sizeDiag(size),
    pct: { w: req.width ?? null, h: req.height ?? null },
    win: capDiag(read(() => appWindow())),
    focused: capDiag(read(() => focused())),
    panes: capDiag({ n: list.length, first: shapeOf(list[0]) }),
    src: src ? { c: src.c, r: src.r } : null,
    tab,
  };
}

// sizeDiag は、popupSize の結果 size を、材料の px と size の項目にして返す（材料を集める処理が投げても、窓の大きさの決め方は残す）。
function sizeDiag(size) {
  const { width, height, ...how } = size;
  return { px: { w: width, h: height }, size: how };
}

// safeDiag は、材料を集める make() を呼び、どこで投げても（herdr app の値の getter や Proxy が投げるなど）、{ error } を返す。
// 材料のせいで窓を開く処理と結果を止めないためである（PR #474 の再レビューの必須 1）。
function safeDiag(make) {
  try {
    return make();
  } catch (e) {
    let msg = "diag failed";
    try {
      msg = String(errorText(e)).slice(0, 200);
    } catch {
      // 誤りの文言も読めない。
    }
    return { error: msg };
  }
}

// finishDiag は、材料 diag に、端末の JSON out から読んだ桁と行を key で足し、extra の項目も足して、JSON で DIAG_TOTAL 文字を超えたら、
// DIAG_CUT の項目を順に外し（外した項目の名前を cut に書く）、それでも超えたら主な項目（px、size、pct、src、pos、key と extra）と長さだけに
// して返す。どこで投げても { error } を返す（safeDiag）。
function finishDiag(diag, key, out, extra = {}) {
  return safeDiag(() => {
    const d = { ...diag, [key]: terminalSize(out), ...extra };
    const n = JSON.stringify(d).length;
    if (n <= DIAG_TOTAL) return d;
    const cut = [];
    for (const k of DIAG_CUT) {
      if (!(k in d)) continue;
      delete d[k];
      cut.push(k);
      const c = { ...d, cut };
      if (JSON.stringify(c).length <= DIAG_TOTAL) return c;
    }
    return { px: d.px, size: d.size, pct: d.pct, src: d.src, pos: d.pos, [key]: d[key], ...extra, error: `diag too long (${n})` };
  });
}

// shapeOf は、v の形を、短い JSON にできる値で返す。数と真偽と null はそのまま、文字列は長さ 40 までに切り、配列は長さと最初の 1 つの形、
// オブジェクトはキーごとの形（キーは 16 個まで）にする。depth は入れ子の深さで、2 より深いものは型の名前だけにする。
function shapeOf(v, depth = 0) {
  if (v === null || v === undefined) return v ?? null;
  switch (typeof v) {
    case "number":
    case "boolean":
      return v;
    case "string":
      return v.length > 40 ? `${v.slice(0, 40)}…` : v;
    case "object":
      break;
    default:
      return typeof v;
  }
  if (depth >= 2) return Array.isArray(v) ? `array(${v.length})` : "object";
  if (Array.isArray(v)) return { length: v.length, first: shapeOf(v[0], depth + 1) };
  const out = {};
  for (const k of Object.keys(v).slice(0, 16)) out[k] = shapeOf(v[k], depth + 1);
  return out;
}

// capDiag は、材料の 1 つの値 v を、JSON で DIAG_MAX 文字を超えるなら、切った文字列にする（結果のラベルを長くしすぎない）。
function capDiag(v) {
  const s = JSON.stringify(v);
  return s && s.length > DIAG_MAX ? `${s.slice(0, DIAG_MAX)}…` : v;
}

// recordDiag は、窓の大きさの材料 diag を、mod の記録に 1 行で書く（kind が diag）。本体の記録にも同じものが入る（結果の diag）。
function recordDiag(cur, diag) {
  record(cur, cur.on, "diag", "popup", undefined, diag, undefined);
}

// terminalSize は、hc label、hc get、hc run の出力 out（端末の JSON）から { c, r }（桁と行）を読む。読めなければ null を返す。
// hc label は、端末の cols と rows を返す（2026-11-30 のオーナーの記録の hc label の結果に入っていた）。
function terminalSize(out) {
  try {
    const t = JSON.parse(out);
    const c = Number(t?.cols);
    const r = Number(t?.rows);
    if (Number.isInteger(c) && Number.isInteger(r) && c > 0 && r > 0) return { c, r };
  } catch {
    // 読めない。
  }
  return null;
}

// sizeKey は、マシン on の端末の番地 address（machine/ の前置きがあってもよい）を、termSizes のキーにする。
function sizeKey(on, address) {
  const i = address.indexOf("/");
  return i > 0 ? `${address.slice(0, i)}/${address.slice(i + 1)}` : `${on ?? ""}/${address}`;
}

// noteSize は、依頼を書いた端末（マシン on の address）の hc label か hc get の出力 out から、端末の桁と行を覚える（popupSize と popupDiag の材料）。
// 前に見た値から変わっていれば、それより前に見たほかの端末の値を、画面の大きさの見積もりに使わないようにする（sizeChanged）。
function noteSize(on, address, out) {
  const t = terminalSize(out);
  if (!t) return;
  const key = sizeKey(on, address);
  const prev = termSizes.get(key);
  const seq = ++sizeSeq;
  if (prev && (prev.c !== t.c || prev.r !== t.r)) sizeChanged = seq;
  if (termSizes.size >= SIZES_MAX) termSizes.clear();
  // changed は、この値が前に見た値から変わったかである（learnCell が、元の端末の桁と行が変わった窓で式を求め直さないため）。
  termSizes.set(key, { ...t, seq, changed: !!prev && (prev.c !== t.c || prev.r !== t.r) });
}

// watchPopups は、開いている窓の端末（ラベル POPUP=<番号>）が hc ls から消えていれば（中のコマンドが終わった）、窓を閉じて、
// 窓を開いた元の端末へキーボードを戻す。端末を読めなければ、次の探索で読み直す。
// 開いている途中の席（窓が無いか、窓の端末にまだラベルが無い。ready が false）は見ない。
// 隠している席（#498）も同じく見て、端末が無くなっていれば席を空ける（窓は無いので閉じず、利用者は別のタブにいるのでフォーカスも戻さない）。
// 窓だけを閉じたときに herdr app が端末も終わらせる（AGENTS.md で決まらない）なら、ここで気づいて席を空ける（記録の name が hidden_gone）。
async function watchPopups() {
  if (watching || popups.size === 0) return;
  watching = true;
  try {
    for (const p of [...popups]) {
      if (!p.ready || (p.overlay == null && !p.hidden)) continue; // 開いている途中
      const cur = { on: p.on, id: p.id, op: "watch", from: p.from };
      let alive = true;
      try {
        const out = await hcRun(["ls", "--json", "--label", `${POPUP}=${p.id}`], p.on, cur);
        alive = (JSON.parse(out).terminals ?? []).length > 0;
      } catch {
        continue;
      }
      if (alive) continue;
      if (!popups.has(p)) continue; // hc ls の間に閉じた
      if (p.hidden) {
        // 出し直している途中なら、出し直しが席の無いことに気づいて開いた窓を閉じる（reshowPopup）。
        popups.delete(p);
        record(cur, p.on, "popup", "hidden_gone", undefined, { hidden_ms: Date.now() - (p.hiddenAt ?? Date.now()), reshowing: p.reshowing || undefined }, undefined);
        continue;
      }
      // 窓を閉じる前に、利用者がまだ窓（かペインの無いところ）にいて、開いたときと同じタブにいるかを見る。
      // 窓の外を押して別のペインやタブへ移った利用者を、元の端末へ引き戻さない（#248 の部品のペインと同じ考え方）。
      const back = stillInPopup(p);
      await closePopups((x) => x === p, false, cur);
      // 元の端末へ pane.focus {terminal} で戻す。その端末を出すペインが無いと分かるときは呼ばない（トーストを出さない）。
      if (back && !paneGone(p.on, p.from)) {
        await command("pane.focus", { terminal: p.on ? `${p.on}/${p.from}` : p.from }, cur).catch(() => {});
      }
    }
  } finally {
    watching = false;
  }
}

// paneGone は、マシン on の端末 address を出すペインが無いと分かるときだけ true を返す。
// panes() の項目の terminal は AGENTS.md に書かれていないが、2026-11-27 のオーナーの記録では入っていた（id は無かった）。
// terminal を持つ項目が 1 つも無ければ（分からない）false を返し、呼び出し側は pane.focus {terminal} を呼ぶ（PR #453 の再レビューの推奨 2）。
function paneGone(on, address) {
  const names = on ? [`${on}/${address}`, address] : [address];
  let list = [];
  try {
    list = panes() ?? [];
  } catch {
    return false;
  }
  const known = list.filter((x) => x && typeof x.terminal === "string");
  return known.length > 0 && !known.some((x) => names.includes(x.terminal));
}

// stillInPopup は、今のフォーカスが窓 p の端末か、ペインの無いところ（窓の中のブロックなど）で、窓を開いたときと同じタブにあるかを返す。
// 読めなければ戻さない。
function stillInPopup(p) {
  let f = null;
  try {
    f = focused();
  } catch {
    return false;
  }
  if (!f) return false;
  if (p.tab != null && f.tab != null && f.tab !== p.tab) return false;
  const term = p.on ? `${p.on}/${p.terminal}` : p.terminal;
  return f.terminal === term || f.terminal === p.terminal || !f.pane;
}

// endPopup は、依頼の番号 id の窓の席を空け、窓の端末を hc kill で終わらせる。close なら窓も閉じる（閉じるボタン）。
// 席が無ければ（mod が既に閉じた）何もしない。
// 席を空けて窓を閉じ、端末を hc kill で終わらせる。処理中の依頼（split など）の終わりを待たない（窓の後始末を遅らせない。
// PR #467 の再レビューの推奨 1）。記録の行の文脈は hcRun に渡す。
// 席は既に空いているので、並んで動く探索の watchPopups と openPopup は、この窓を閉じ直さない。
// gen は、呼んだ帯を置いた窓の番号（props の gen）である。席の今の窓の番号と違う（出し直す前の窓の帯）か、席を隠している（隠すために
// mod が閉じた窓の帯）なら、利用者が閉じた窓ではないので何もしない（#498）。gen が無い（この版より前の帯）なら、今までどおり番号を見ない。
async function endPopup(id, close = false, gen = undefined) {
  for (const p of [...popups]) {
    if (p.id !== id) continue;
    if (p.hidden || (gen !== undefined && p.gen !== gen)) continue;
    popups.delete(p);
    const cur = { on: p.on, id: p.id, op: close ? "close_button" : "window_gone", from: p.from };
    if (close && p.overlay != null) closeOverlayQuietly(p.overlay, cur);
    if (p.terminal) await hcRun(["kill", p.terminal], p.on, cur).catch(() => {});
  }
}

// popupProps は、この写しが窓の上の帯なら、その props（{ popup, title }）を返す。そうでなければ null を返す。
function popupProps() {
  try {
    const p = props();
    return p && p.popup != null ? p : null;
  } catch {
    return null;
  }
}

// closePopups は、match に合う開いた窓を閉じる。kill なら、先に窓の端末を hc kill で終わらせる。
// 隠している窓（#498）も閉じる（席を空け、kill なら端末を終わらせる。窓は無いので closeOverlay は呼ばない）。出し直している途中なら、
// 出し直しが席の無いことに気づいて開いた窓を閉じる（reshowPopup）。
async function closePopups(match, kill, cur) {
  for (const p of [...popups]) {
    if (!match(p) || (p.overlay == null && !p.hidden)) continue;
    popups.delete(p);
    if (p.hidden) record(cur, p.on, "popup", "hidden_close", undefined, { hidden_ms: Date.now() - (p.hiddenAt ?? Date.now()), kill }, undefined);
    if (kill && p.terminal) await hcRun(["kill", p.terminal], p.on, cur).catch(() => {});
    if (p.overlay != null) closeOverlayQuietly(p.overlay, cur);
  }
}

// fromTab は、マシン on の端末 address（依頼を書いた元の端末）があるタブの番号を返す（窓の属するタブ。followTabs。#498）。hc を打たない。
// 依頼を処理する時点の focused().tab は使わない（キーを押してすぐ別のタブへ移ると、移った先のタブを覚え、元のタブへ戻ったときに窓を隠して、
// キーだけが見えない部品へ届く。PR #499 のレビューの必須 1）。
//   1. focused().terminal が元の端末なら、focused().tab
//   2. そうでなければ、panes() の項目のうち terminal が元の端末のものの tab（2026-12-02 のオーナーの記録で、panes() はタブをまたいだ
//      すべてのペインを返し、項目は pane、terminal、tab（focused().tab と同じマシンの前置き付きの形）を持っていた）
//   3. どちらでも引けなければ null を返す（その窓は隠さず、今までどおり出たままにする）。理由を記録に残す（name が no_tab）
// 元の端末のタブが今のタブでなければ、窓はいったんその場に出し、見張り始めた（ready）後の最初の刻みで隠す（followTabs）。
function fromTab(on, address, id, cur) {
  const names = on ? [`${on}/${address}`, address] : [address];
  let f = null;
  try {
    f = focused();
  } catch {
    f = null;
  }
  if (f && names.includes(f.terminal) && typeof f.tab === "string") return f.tab;
  let list = [];
  try {
    list = panes();
    if (!Array.isArray(list)) list = [];
  } catch {
    list = [];
  }
  for (const p of list) {
    try {
      if (p && names.includes(p.terminal) && typeof p.tab === "string") return p.tab;
    } catch {
      // 読めない項目は飛ばす。
    }
  }
  record(cur, on, "popup", "no_tab", undefined, { id, panes: list.length, focused: shapeOf(f?.terminal) }, undefined);
  return null;
}

// popupShown は、見えている窓（開いている途中と、出し直している途中を含む。隠している窓を除く）があるかを返す（popup と popup_show の busy。#498）。
function popupShown() {
  for (const p of popups) {
    if (!p.hidden || p.reshowing) return true;
  }
  return false;
}

// followTabs は、窓の属するタブ（席の tab。依頼を書いた元の端末のタブ。fromTab）から別のタブ（別のスペースのタブを含む）へ移ったら窓を隠し
// （hidePopup）、元のタブへ戻ったら同じ端末を同じ大きさと位置の窓に出し直す（reshowPopup）。隠している間に元のタブが閉じられたと
// 分かれば、出し直さずにポップアップを閉じる（endHidden）。poll の刻み（TICK_MS）ごとに、窓がある間だけ呼ぶ。hc を打たず、投げない（#498）。
//
// タブの変化を知る口: AGENTS.md には、タブやフォーカスが変わったことを mod に知らせる口（on_* や待てる関数）が無い。render は
// 「live data（focus を含む）が変わるたびに」呼び直されるが、render の中で窓を開け閉めするのは避け、刻みのタイマーで focused() を
// 読み比べる（focused() は herdr app の中の値の読み取りで、hc も exec も使わない）。このため、タブを移ってから窓が閉じるまでは
// 刻みの TICK_MS（50 ms）ほど遅れる。
// AGENTS.md は、窓の端末にキーボードがあるときも focused().tab は「今の窓の文脈」（下のタブ）を表すと書くので、窓を押していても
// タブの比べ方は変わらない。focused() が読めない、tab が無い、席の tab が無い（null。fromTab が引けなかった）ときは、隠しも出し直しもしない（今までどおり）。
// 隠す席を先に、出し直す席を後に扱う（別のタブの窓を隠してから、このタブの窓を出す）。
function followTabs() {
  let f = null;
  try {
    f = focused();
  } catch {
    return;
  }
  const now = typeof f?.tab === "string" ? f.tab : null;
  if (now === null) return;
  for (const p of [...popups]) {
    if (!p.ready || p.hidden || p.overlay == null || p.tab == null) continue;
    if (p.tab !== now) {
      hidePopup(p, f);
      continue;
    }
    // 見えている間の、フォーカスがポップアップ（窓の端末か元の端末）にあるか（隠す刻みでは、focused() は既に移った先を指す）。
    p.lastFocus = onPopup(p, f.terminal) ? "popup" : "other";
  }
  for (const p of [...popups]) {
    if (!p.hidden || p.reshowing) continue;
    if (p.tab === now) {
      reshowPopup(p).catch(() => {});
    } else if (tabGone(p.tab, now)) {
      endHidden(p, "tab-gone").catch(() => {});
    }
  }
}

// onPopup は、端末の番地 t が、席 p の窓の端末か元の端末（マシンの前置きの有無を問わない）かを返す。
function onPopup(p, t) {
  if (typeof t !== "string") return false;
  const q = (a) => (p.on ? `${p.on}/${a}` : a);
  return t === p.terminal || t === q(p.terminal) || t === p.from || t === q(p.from);
}

// hidePopup は、席 p の窓を閉じて隠す。端末は終わらせない（#498）。窓の上の帯の close は、席の hidden で見分けて端末を終わらせない（endPopup）。
// 窓を閉じる前の、フォーカスがポップアップ（窓の端末か元の端末）にあったかを focusAt に覚える（出し直した後に元の端末へ戻すかを決める）。
// f は今の focused() である。投げない。
function hidePopup(p, f) {
  const cur = { on: p.on, id: p.id, op: "hide", from: p.from };
  p.focusAt = p.lastFocus ?? null;
  p.hidden = true;
  p.hiddenAt = Date.now();
  p.hides = (p.hides ?? 0) + 1;
  const id = p.overlay;
  p.overlay = null;
  // 窓を閉じられなくても（既に閉じている）、隠したものとして扱う。閉じられずに窓が残ったときは、出し直すと窓が 2 つになりうるが、
  // closeOverlay が投げる場面は AGENTS.md に無く、記録の closeOverlay の行の error で分かる。
  closeOverlayQuietly(id, cur);
  record(cur, p.on, "popup", "hide", undefined, { tab: shapeOf(p.tab), now: shapeOf(f?.tab), focus: p.focusAt, n: p.hides }, undefined);
  flushSoon();
}

// reshowPopup は、隠している席 p の端末を、覚えた spec（大きさと位置）の窓に出し直す（#498）。hc を打たない。
// 出し直す間に席が空いた（popup_close、端末が終わった）か、また別のタブへ移った後に開けたなら、開いた窓を閉じる（また移ったときは、
// 次の刻みで出し直す）。
// openOverlay が投げたら（AGENTS.md で決まらない読みが外れた）、理由を記録に残し、席を空けて端末を hc kill で終わらせる（本体の側は、
// 部品の client の終わりでポップアップを閉じ、開いたままのポップアップを待ち続けない）。
// 出し直した後のフォーカス: 窓の端末へキーボードを移す命令は無い（openWindow の注）ので呼ばない。隠す前にフォーカスがポップアップ
// （窓の端末か元の端末）にあり、出し直した後のフォーカスが元のタブの別のペインなら、元の端末へ pane.focus {terminal} で戻す
// （元の端末で打ったキーで部品を操作できる。FR-325）。元の端末にあれば何もしない（タブへ戻ると herdr app がそのタブのフォーカスを戻す見込み）。
async function reshowPopup(p) {
  p.reshowing = true;
  const cur = { on: p.on, id: p.id, op: "reshow", from: p.from };
  const hiddenMs = Date.now() - (p.hiddenAt ?? Date.now());
  const gen = ++windowGen;
  let spec = null;
  let id = null;
  try {
    spec = specWithGen(p.spec, gen);
    id = await openOverlay(spec);
  } catch (e) {
    record(cur, p.on, "overlay", "openOverlay", spec, undefined, errorText(e));
    p.reshowing = false;
    if (popups.has(p)) await endHidden(p, `reshow failed: ${errorText(e).slice(0, 200)}`);
    return;
  }
  record(cur, p.on, "overlay", "openOverlay", spec, id, undefined);
  p.reshowing = false;
  if (!popups.has(p)) {
    closeOverlayQuietly(id, cur);
    record(cur, p.on, "popup", "reshow", undefined, { hidden_ms: hiddenMs, closed: true }, undefined);
    flushSoon();
    return;
  }
  p.overlay = id;
  p.gen = gen;
  p.hidden = false;
  let focus = "kept";
  let f = null;
  try {
    f = focused();
  } catch {
    f = null;
  }
  const from = p.on ? `${p.on}/${p.from}` : p.from;
  if (f?.tab !== p.tab) {
    focus = "moved";
  } else if (p.focusAt === "popup" && !onPopup(p, f?.terminal) && !paneGone(p.on, p.from)) {
    focus = "from";
    await command("pane.focus", { terminal: from }, cur).catch(() => {
      focus = "from-failed";
    });
  }
  record(cur, p.on, "popup", "reshow", undefined, { hidden_ms: hiddenMs, focus, at: p.spec?.at ?? null, px: { w: p.spec?.width, h: p.spec?.height } }, undefined);
  flushSoon();
}

// specWithGen は、窓の spec の帯の props の gen を gen に替えた写しを返す（ほかは同じ大きさと位置と中身）。
function specWithGen(spec, gen) {
  const [band, ...rest] = spec.layout.children;
  return {
    ...spec,
    layout: {
      ...spec.layout,
      children: [{ ...band, content: { ...band.content, props: { ...band.content.props, gen } } }, ...rest],
    },
  };
}

// endHidden は、隠している席 p を、出し直さずに閉じる（席を空け、端末を hc kill で終わらせる）。why は記録に書く理由である（#498）。
async function endHidden(p, why) {
  if (!popups.delete(p)) return;
  const cur = { on: p.on, id: p.id, op: "hide", from: p.from };
  record(cur, p.on, "popup", "hidden_end", undefined, { why, hidden_ms: Date.now() - (p.hiddenAt ?? Date.now()), tab: shapeOf(p.tab) }, undefined);
  if (p.terminal) await hcRun(["kill", p.terminal], p.on, cur).catch(() => {});
  flushSoon();
}

// tabGone は、タブ tab が閉じられたと分かるときだけ true を返す（#498）。spaces() の各スペースの tabs から、タブの番号（文字列か、id の
// 文字列）を集め、今のタブ now を含む（集めた番号が focused().tab と同じ形と確かめられた）のに tab を含まないときである。
// spaces() が無い、投げる、形が違う、今のタブを含まないときは false を返す（閉じられたと決めない。端末が終われば watchPopups が気づく）。
function tabGone(tab, now) {
  try {
    if (typeof herdrApi.spaces !== "function") return false;
    const list = herdrApi.spaces();
    if (!Array.isArray(list)) return false;
    const ids = new Set();
    for (const s of list) {
      const tabs = Array.isArray(s?.tabs) ? s.tabs : [];
      for (const t of tabs) {
        if (typeof t === "string") ids.add(t);
        else if (typeof t?.id === "string") ids.add(t.id);
      }
    }
    return ids.has(now) && !ids.has(tab);
  } catch {
    return false;
  }
}

// closeOverlayQuietly は、窓 id を閉じる。既に閉じていて誤りになっても無視する。cur は記録の行の文脈である。
function closeOverlayQuietly(id, cur = NO_TRACE) {
  try {
    const r = closeOverlay(id);
    record(cur, cur.on, "overlay", "closeOverlay", { id }, r, undefined);
    if (r && typeof r.catch === "function") r.catch(() => {});
  } catch (e) {
    // 既に閉じている。
    record(cur, cur.on, "overlay", "closeOverlay", { id }, undefined, errorText(e));
  }
}

// findSplit は、マシン on で、ラベル SPLIT=<id> の付いた端末と、その端末を出しているペインを、FIND_MS まで探す。
// 新しい端末の中のスクリプトがラベルを付けるまでと、herdr app の panes() に新しいペインが出るまでを待つ。
// 返すのは { terminal, pane } で、見つからなければそれぞれ null である。
// mod は setTimeout を使えないので、別のマシンでは sleep を挟み、このコンピューターでは読み直す回数を限る。
async function findSplit(on, id, cur) {
  const deadline = Date.now() + FIND_MS;
  let terminal = null;
  for (let i = 0; i < 50 && Date.now() < deadline; i++) {
    if (!terminal) {
      const out = await hcRun(["ls", "--json", "--label", `${SPLIT}=${id}`], on, cur).catch(() => "{}");
      let terms = [];
      try {
        terms = JSON.parse(out).terminals ?? [];
      } catch {
        terms = [];
      }
      terminal = terms[0]?.address ?? null;
    }
    if (terminal) {
      const pane = await paneOf(on, terminal, cur).catch(() => null);
      if (pane) {
        await hcRun(["label", terminal, `${SPLIT}=`], on, cur).catch(() => {});
        return { terminal, pane };
      }
    }
    if (on) await exec("sleep", ["0.1"], { on, timeout: HC_TIMEOUT_MS }).catch(() => {});
  }
  return { terminal, pane: null };
}

// labelsEvent は、hc events の 1 行 line が端末のラベルの変化（params.type が labels）なら、{ terminal, labels } を返す。
// そうでなければ null を返す。番地はそのマシンの番地である（hc events はそのマシンの hc で動かす）。
function labelsEvent(line) {
  try {
    const p = JSON.parse(line)?.params;
    const labels = p?.data?.labels;
    if (p?.type === "labels" && typeof p.terminal === "string" && labels && typeof labels === "object") {
      return { terminal: p.terminal, labels };
    }
  } catch {
    // 変化の知らせでない。
  }
  return null;
}

// firstLineEvent は、先回りの待ちが返した最初の行（今の様子。{"terminals":[{"address":…,"labels":{…}}, …]}）line から、
// 引き受けられる依頼（ほかの mod の印が無く、mod が処理していない依頼）を持つ端末を 1 つ選び、{ terminal, labels } を返す（#476）。
// 直前に処理した端末 lastTerm より、ほかの端末を先にする（頼み続ける端末がほかの端末を待たせ続けない）。
// 選べなければ（形が違う、ラベルが無い、引き受けられる依頼が無い）null を返す。wakeLoop はそのとき探索を起こす。
function firstLineEvent(line, lastTerm, mod, on) {
  let terms;
  try {
    terms = JSON.parse(line)?.terminals;
  } catch {
    return null;
  }
  if (!Array.isArray(terms)) return null;
  const ready = [];
  for (const t of terms) {
    const labels = t?.labels;
    if (typeof t?.address !== "string" || !labels || typeof labels !== "object" || labels[PENDING] !== "1") continue;
    const [where, address] = machineOf(on, t.address);
    const open = Object.keys(labels).some((k) => {
      if (!k.startsWith(REQ)) return false;
      const id = k.slice(REQ.length);
      const owner = labels[CLAIM + id];
      const mark = `${where ?? ""}/${address}/${id}`;
      return (!owner || owner === mod.nonce) && !mod.handled.has(mark) && !inFlight.has(mark);
    });
    if (open) ready.push({ terminal: t.address, labels });
  }
  return ready.find((e) => e.terminal !== lastTerm) ?? ready[0] ?? null;
}

// firstShape は、先回りの待ちの最初の行 line の形の要約を返す（#476。本物の hc events の最初の行の形を、mod の記録で確かめるため）。
// 端末の数（n）と、ラベルを持つ端末の数（labels）と、pending の印を持つ端末の数（pending）だけを書き、番地とラベルの値は書かない。
function firstShape(line) {
  if (!line) return { error: "none" };
  try {
    const terms = JSON.parse(line)?.terminals;
    if (!Array.isArray(terms)) return { error: "no-terminals" };
    const withLabels = terms.filter((t) => t?.labels && typeof t.labels === "object");
    return { n: terms.length, labels: withLabels.length, pending: withLabels.filter((t) => t.labels[PENDING] === "1").length };
  } catch {
    return { error: "parse", len: line.length };
  }
}

// machineOf は、マシン on の hc ls が返した番地 address を、[その端末のあるマシン, そのマシンでの番地] にする。
// このコンピューター（on が null）の hc が <マシン>/t72 の形で返したら、そのマシンの t72 にする。そうでなければそのまま返す。
function machineOf(on, address) {
  const i = typeof address === "string" ? address.indexOf("/") : -1;
  if (on == null && i > 0) return [address.slice(0, i), address.slice(i + 1)];
  if (on != null && typeof address === "string" && address.startsWith(`${on}/`)) return [on, address.slice(on.length + 1)];
  return [on, address];
}

// machineNames は、依頼を探すマシンの名前を返す。null はこのコンピューターである。
// 使えないマシンと、エージェントの一時的なマシンは除く。
function machineNames() {
  const names = [null];
  let list = [];
  try {
    list = machines() ?? [];
  } catch {
    list = [];
  }
  for (const m of list) {
    if (!m || m.name == null || m.temporary || m.layout === "unavailable") continue;
    names.push(m.name);
  }
  return names;
}

// hcRun は、マシン on で hc を args で動かし、標準出力を返す。0 でない終了コードなら誤りにする。
// cur は記録の行の文脈である。行の time は呼び出しの終わりの時刻で、start に始めの時刻、ms に長さを書く（呼び出しの長さと、その前の待ちを分けるため。#469）。
// 長さが HC_SLOW_MS 以上なら、行に slow の印と slowInfo の様子を足す（#585）。
async function hcRun(args, on, cur = NO_TRACE) {
  const opts = { timeout: HC_TIMEOUT_MS };
  if (on) opts.on = on;
  const t0 = Date.now();
  // others は、この呼び出しを始めたときに返っていなかった、ほかの hc の数である。
  const others = hcRunning;
  const rec = (result, error) => {
    const ms = Date.now() - t0;
    const extra = { start: new Date(t0).toISOString(), ms };
    if (ms >= HC_SLOW_MS) Object.assign(extra, slowInfo(on, others));
    record(cur, on, "hc", args[0], args, result, error, extra);
  };
  let r;
  hcRunning++;
  try {
    r = await exec("hc", args, opts);
  } catch (e) {
    rec(undefined, errorText(e));
    throw e;
  } finally {
    hcRunning--;
  }
  const code = r.code ?? r.status ?? r.exit_code ?? 0;
  if (code !== 0) {
    const msg = String(r.stderr ?? "").trim();
    const err = `hc ${args[0]}: ${msg || `exit ${code}`}`;
    rec(undefined, err);
    throw new Error(err);
  }
  const out = String(r.stdout ?? "");
  rec(out, undefined);
  return out;
}

// slowInfo は、遅かった hc の 1 回の記録の行に足す項目を返す（#585）。slow は印で、hc_running はその呼び出しを始めたときに返っていなかった
// ほかの hc の数 others、machine は herdr app の machines() のマシン on の項目（このコンピューターと、項目が無いときと、machines() が投げたときは足さない）である。
// machine は、遅れが herdr app からそのマシンへつなぐ経路によるものかを見るために残す。項目の中身の形は確かめていないので、そのまま
// （JSON で TRACE_MAX_FIELD を超えたら切って）写す。読めなくても投げない。
function slowInfo(on, others) {
  const info = { slow: true, hc_running: others };
  if (!on) return info;
  try {
    const m = (machines() ?? []).find((x) => x && x.name === on);
    if (m) {
      const s = JSON.stringify(m);
      info.machine = s.length > TRACE_MAX_FIELD ? `${s.slice(0, TRACE_MAX_FIELD)}…` : m;
    }
  } catch {
    // 足さない。
  }
  return info;
}

// hcLabelSet は、マシン on の端末 address に hc label で kvs を書き、書いた後のラベルを返す。
// hc label は書いた後の端末を JSON で返す（2026-11-27 のオーナーの記録で、labels を含んでいた）。読めなければ hc get で読み直す。
// address は依頼を書いた端末なので、返った端末の桁と行を窓の大きさの材料として覚える（noteSize。#473）。
async function hcLabelSet(address, on, kvs, cur) {
  const out = await hcRun(["label", address, ...kvs], on, cur);
  noteSize(on, address, out);
  try {
    const labels = JSON.parse(out)?.labels;
    if (labels && typeof labels === "object") return labels;
  } catch {
    // 読み直す。
  }
  return hcLabels(address, on, cur);
}

// hcLabels は、マシン on の端末 address のラベルを返す。address は依頼を書いた端末なので、桁と行も覚える（noteSize）。
async function hcLabels(address, on, cur) {
  const out = await hcRun(["get", address, "--json"], on, cur);
  noteSize(on, address, out);
  const info = JSON.parse(out);
  return info.labels ?? {};
}

// command は、herdr app の命令を動かす。{ error } が返れば誤りにする。cur は記録の行の文脈で、cur.on のマシンの記録に書く。
async function command(name, args, cur = NO_TRACE) {
  const on = cur.on;
  // 命令が効いたかを見られるように、呼ぶ前の focused() も記録に残す（record は呼んだ後の値を focused に書く）。
  const before = traceFocused(on);
  const t0 = Date.now();
  const extra = () => ({ focused_before: before, start: new Date(t0).toISOString(), ms: Date.now() - t0 });
  let r;
  try {
    r = await run(name, args);
  } catch (e) {
    record(cur, on, "run", name, args, undefined, errorText(e), extra());
    throw e;
  }
  record(cur, on, "run", name, args, r, undefined, extra());
  if (r && typeof r === "object" && r.error) throw new Error(`${name}: ${r.error}`);
  return r;
}

// 調べるための記録（2026-11-27。#452）。
//
// mod が herdr app の命令（run）と hc を呼ぶたびに、時刻、依頼の番号と op、命令の名前、引数、結果か誤り、そのときの focused() と、
// 関係するペイン（引数と依頼の端末に出てくるペインと、フォーカスのあるペイン）の panes() の項目を、1 行の JSON にする。
// 依頼を処理したマシン（exec の on）の ~/.local/state/vi-imitation/herdr-app-mod.log に追記する。
// 同じディレクトリに目印のファイル herdr-app-mod.debug があるときだけ書く。目印の有無は、マシンごとに TRACE_CHECK_MS ごとに確かめる。
// 記録はメモリに溜め、探索の終わりと知らせの処理の終わりに、マシンごとに 1 回の exec で書く（SSH の往復を増やさない）。
// 書き出し（flushSoon）は待たずに次へ進む（書き出しの往復を、依頼の引き受けから窓を出すまでの間と、次の依頼の引き受けの前に挟まない。#469）。
// ファイルが TRACE_MAX_BYTES を超えたら、後ろの半分だけを残す。書けなくても（sh が無い Windows など）、依頼の処理は止めない。
// 行に付ける文脈（依頼の番号、op、依頼の端末）は、呼び出しごとに cur（{ on, id, op, from }）で渡す。探索と知らせの処理は並んで動くので、
// 1 つの「今の文脈」を入れ替える形では、行に別の依頼の番号が付く（PR #467 のレビューの推奨 3）。
const TRACE_DIR = '"$HOME/.local/state/vi-imitation"';
const TRACE_CHECK_MS = 30000;
const TRACE_MAX_BYTES = 1048576;
const TRACE_MAX_FIELD = 2000;
// NO_TRACE は、依頼に結び付かない行の文脈である。
const NO_TRACE = Object.freeze({ on: null, id: null, op: null, from: null });
const trace = {
  // marks は、マシンごとの目印の有無と、次に確かめる時刻である。
  marks: new Map(),
  // lines は、マシンごとの、まだ書いていない記録である。
  lines: new Map(),
  // flushing は、書き出しを 1 つずつ動かす鎖である（行の順を保ち、ファイルの切り詰めを重ねない）。写しの間で共有する。
  flushing: Promise.resolve(),
};

// flushSoon は、溜めた記録の書き出しを、前の書き出しの後ろに積む。待たなくてよい（誤りは投げない）。
function flushSoon() {
  trace.flushing = trace.flushing.then(flushTrace, flushTrace);
  return trace.flushing;
}

// refreshTrace は、マシン on の目印のファイルの有無を、前に確かめてから TRACE_CHECK_MS が経っていれば確かめ直す。
async function refreshTrace(on) {
  const key = on ?? "";
  const m = trace.marks.get(key);
  if (m && m.until > Date.now()) return;
  trace.marks.set(key, { on: m?.on ?? false, until: Date.now() + TRACE_CHECK_MS });
  let enabled = false;
  try {
    const opts = { timeout: HC_TIMEOUT_MS };
    if (on) opts.on = on;
    const r = await exec("sh", ["-c", `[ -e ${TRACE_DIR}/herdr-app-mod.debug ] && echo 1`], opts);
    enabled = String(r.stdout ?? "").trim() === "1";
  } catch {
    enabled = false;
  }
  trace.marks.set(key, { on: enabled, until: Date.now() + TRACE_CHECK_MS });
}

// traceFocused は、マシン on で目印があれば今の focused() を返す。無ければ undefined を返す（記録しないときは読まない）。
function traceFocused(on) {
  if (!trace.marks.get(on ?? "")?.on) return undefined;
  try {
    return focused();
  } catch (e) {
    return { error: errorText(e) };
  }
}

// record は、マシン on で目印があれば、命令 1 回の記録を、文脈 cur（依頼の番号、op、依頼の端末）を付けて溜める。記録を作れなくても投げない。
// focused には記録するとき（命令の後）の focused() を書く。extra の項目（run の呼ぶ前の focused_before、呼び出しの始めの時刻 start、
// 長さ ms、遅かった hc の slow、hc_running、machine。#585）があれば、行に足す。
function record(cur, on, kind, name, args, result, error, extra = {}) {
  const key = on ?? "";
  if (!trace.marks.get(key)?.on) return;
  try {
    let f = null;
    try {
      f = focused();
    } catch (e) {
      f = { error: errorText(e) };
    }
    let list = [];
    try {
      list = panes() ?? [];
    } catch {
      list = [];
    }
    const words = new Set(
      [cur.from, args?.pane, args?.terminal, args?.target, f?.pane, f?.terminal, ...(Array.isArray(args) ? args : [])]
        .filter((x) => typeof x === "string")
        .flatMap((x) => [x, x.includes("/") ? x.slice(x.indexOf("/") + 1) : x]),
    );
    const related = list
      .filter((p) => p && (words.has(p.id) || words.has(p.terminal) || p.focused))
      .map((p) => ({ id: p.id, terminal: p.terminal, focused: p.focused }));
    const cut = (v) => {
      const s = typeof v === "string" ? v : JSON.stringify(v);
      return s && s.length > TRACE_MAX_FIELD ? `${s.slice(0, TRACE_MAX_FIELD)}…` : v;
    };
    const line = JSON.stringify({
      time: new Date().toISOString(),
      start: extra.start,
      ms: extra.ms,
      slow: extra.slow,
      hc_running: extra.hc_running,
      machine: extra.machine,
      id: cur.id,
      op: cur.op,
      from: cur.from,
      on,
      kind,
      name,
      args: cut(args),
      result: cut(result),
      error,
      focused_before: extra.focused_before,
      focused: f,
      panes: related,
    });
    if (!trace.lines.has(key)) trace.lines.set(key, { on, lines: [] });
    trace.lines.get(key).lines.push(line);
  } catch {
    // 記録を作れなくても、依頼の処理は続ける。
  }
}

// flushTrace は、溜めた記録をマシンごとに追記する。書けなければ捨てる。
async function flushTrace() {
  const all = [...trace.lines.values()];
  trace.lines.clear();
  for (const { on, lines } of all) {
    if (lines.length === 0) continue;
    const script =
      // 記録にはパスやコマンドの引数が入るので、本人だけが読める権限で作る（umask 077。PR #453 の再レビューの推奨 1）。
      `umask 077; d=${TRACE_DIR}; [ -e "$d/herdr-app-mod.debug" ] || exit 0; f="$d/herdr-app-mod.log"; ` +
      `printf '%s\\n' "$@" >> "$f" || exit 0; ` +
      `s=$(wc -c < "$f"); if [ "$s" -gt ${TRACE_MAX_BYTES} ]; then ` +
      `tail -c ${TRACE_MAX_BYTES / 2} "$f" | sed 1d > "$f.tmp" && mv "$f.tmp" "$f"; fi`;
    try {
      const opts = { timeout: HC_TIMEOUT_MS };
      if (on) opts.on = on;
      await exec("sh", ["-c", script, "sh", ...lines], opts);
    } catch {
      // 書けなくても続ける。
    }
  }
}

function errorText(e) {
  return e && e.message ? e.message : String(e);
}
