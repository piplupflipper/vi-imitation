package extmgr

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// CheckoutOptions は、Checkout の設定である。
type CheckoutOptions struct {
	// Git は、git の実行ファイルの名前かパスである。空なら "git" を PATH から探す。
	Git string
	// Env は、git の子プロセスに、呼び出したプロセスの環境変数に足して渡す環境変数（"名前=値"）である（Options.Env と同じ扱い）。
	Env []string
	// Local は、使うコミットを既に取得しているかもしれない、ほかの Checkout の取得先（src）の絶対パスの列である。
	// 使うコミットを持つものがあれば、取得元からではなくそこから写す。無いディレクトリを並べてもよい。並べたディレクトリは書き換えない。
	Local []string
	// Progress は、受信の進み具合を知らせる関数である。nil なら知らせない。
	// 受信する git（1 コミットだけの取得、全履歴への切り替え、取得し直し）を起動するたびに、Percentage を負にして 1 回呼び、
	// その後は、git が受信の進み具合を出すたびに呼ぶ（間引かない）。受信の後の処理の間は、最後の値で呼ぶことがある。
	Progress func(Receiving)
	// Log は、ログに書く 1 行を受け取る関数である。nil なら渡さない。
	// 受信する git の出力（書き換える途中の進み具合の行は 1 秒に 1 行まで）と、全履歴の取得に切り替えた理由、取得し直す理由を渡す。
	//
	// Progress と Log は、Checkout を呼んだ goroutine とは別の goroutine から呼ぶことがある。
	// 同時には呼ばず、Checkout が返った後にも呼ばない。長く待つ処理をすると、git の受信が止まる。
	Log func(line string)
}

// Checkout は、取得元 repo の version のコミットを src のディレクトリに取得して取り出し、そのハッシュを返す。
// tree-sitter の拡張機能と markdown の拡張機能が、パーサのソースを取得するのに使う（FR-142、FR-357。internal/tsparser）。
// 版の解決の結果は Sync と同じだが、Sync と違い、履歴を取得せず、使う 1 コミットだけを取得する（#611）。
//
// 手順は次のとおりである。
//
//   - src に git のリポジトリが無ければ作る。あれば取得元を repo にそろえ、途中で止まった git の跡を消す（removeLeftovers）。
//     git のリポジトリとして読めないものは、消して作り直す
//   - 使うコミットを決める。pinned が空でなければ（ロックファイルの記録）そのコミットである。
//     空なら、取得元に問い合わせ（git ls-remote）、version をタグ、ブランチ、コミットの完全なハッシュの順に探す
//   - そのコミットが src にあれば取得しない。opts.Local のどれかにあれば、そこから写す。どちらにも無ければ、取得元から 1 コミットだけを取得する。
//     pinned のコミットが src か opts.Local にあれば、取得元に届かなくてもよい
//   - 1 コミットだけの取得ができなければ、Sync と同じ全履歴の取得と版の解決に切り替える（fetchAll）。
//     取得元に届かないときは、切り替えずに誤りを返す（同じ待ちを 2 回しないため）
//   - 作業ツリーをそのコミットにし、追跡していないファイルを消す。コミットはあるのに、指すツリーが読めないか取り出せなければ（中身の欠けたソース）、
//     1 回だけ別のディレクトリに取得し直し、成り立ったら src と入れ替える（refetch）。取得し直せなければ、src を残して誤りを返す
//
// git には src の .git だけを使わせる。src の .git がリポジトリとして読めなくても、src を含む利用者のリポジトリには触らない。
//
// 同じ src の Checkout を同時に呼ばないことは、呼び出し側が保証する（tsparser は置き場所の flock を取ってから呼ぶ）。
// src に残った git のロックのファイルを、前の git が途中で止まった跡とみなして消すためである。
//
// repo と version は、"-" で始まるもの、空のもの、相対パスの repo を拒む。pinned は 40 桁か 64 桁の小文字の 16 進数にする。
// git が見つからなければ ErrGitNotFound を包んだ誤りを返す。
// git の子プロセスは Sync と同じく、別のプロセスグループで、呼び出したプロセスが終われば SIGKILL を受け取る形で起動する（Start）。
// ctx が終われば、子プロセスのプロセスグループを SIGKILL で止め、ctx.Err() を返す。
func Checkout(ctx context.Context, src, repo, version, pinned string, opts CheckoutOptions) (string, error) {
	switch {
	case repo == "" || strings.HasPrefix(repo, "-"):
		return "", fmt.Errorf("repo %q は空にせず、- で始めない", RedactURL(repo))
	case IsRelativeRepo(repo):
		return "", fmt.Errorf("repo %q は相対パスにしない（URL か絶対パスにする）", repo)
	case version == "" || strings.HasPrefix(version, "-"):
		return "", fmt.Errorf("version %q は空にせず、- で始めない", version)
	case pinned != "" && !fullHash.MatchString(pinned):
		return "", fmt.Errorf("コミット %q は 40 桁か 64 桁の小文字の 16 進数にする", pinned)
	}
	s := newSyncer(Options{Git: opts.Git, Env: opts.Env})
	s.checkoutOpts = &opts
	if _, err := exec.LookPath(s.opts.Git); err != nil {
		return "", fmt.Errorf("%w（%s）: %w", ErrGitNotFound, s.opts.Git, err)
	}
	// 前の取得し直しが途中で強制終了した跡を消す。
	if err := os.RemoveAll(refetchDir(src)); err != nil {
		return "", err
	}
	t := &target{spec: Spec{Repo: repo, Version: version}, pinned: pinned != "", commit: pinned}
	commit, err := s.fetchOne(ctx, src, t, opts.Local)
	if err != nil {
		return "", err
	}
	if cerr := s.checkoutWhole(ctx, src, commit); cerr != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		// cerr は、取り出しの前にツリーが読めないと気づいたもの（checkoutWhole）か、取り出しの失敗である。
		s.logf("ソースのコミットを取り出せないので、中身が欠けているとみなして取得し直す: %s", reason(cerr))
		if commit, err = s.refetch(ctx, src, t, opts.Local); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			// 利用者への知らせは誤りの 1 行目だけを出すので、取得し直せない理由を先に書く。
			return "", fmt.Errorf("%w\n取得し直す前にコミットを取り出せなかった理由: %w", err, cerr)
		}
	}
	return commit, nil
}

// refetchDir は、src を取得し直す間に使うディレクトリである。入れ替えを名前の変更で行うので、src の隣に置く。
func refetchDir(src string) string {
	return filepath.Join(filepath.Dir(src), ".refetch-"+filepath.Base(src))
}

// refetch は、t の目的のコミットを別のディレクトリに取得し直して取り出し、成り立ったら src と入れ替え、そのハッシュを返す。
// 目的のコミットはあるのに取り出せない src（コミットの指すツリーかファイルの中身が欠けたもの）から戻るのに使う。
// git は、受信したオブジェクトが少ないと、受信しながら 1 つずつ書く（fetch.unpackLimit）ので、その途中で止まると欠けたソースが残る。
// fetchDepth1 はこの書き方をさせないが、fetchAll の git fetch と、#611 より前の版の git fetch が残すことがある。
// 取得し直せなければ、src を変えずに誤りを返す。
// 取得し直せても、src を消せなければ（src の中に消せないファイルがあるときなど）、入れ替えずに誤りを返す。
// このときは、src のうち消せたものは無くなっていて、取得し直したものも残さない。
func (s *syncer) refetch(ctx context.Context, src string, t *target, local []string) (string, error) {
	dir := refetchDir(src)
	defer os.RemoveAll(dir) //nolint:errcheck // 失敗したときの後始末。残っても次の Checkout の始めに消す
	commit, err := s.fetchOne(ctx, dir, t, local)
	if err != nil {
		return "", err
	}
	if err := s.checkoutWhole(ctx, dir, commit); err != nil {
		return "", err
	}
	if err := os.RemoveAll(src); err != nil {
		return "", err
	}
	return commit, os.Rename(dir, src)
}

// checkoutWhole は、commit の指すツリーが src のリポジトリで読めることを確かめてから、作業ツリーを commit にする（checkout）。
// ツリーが読めなければ、作業ツリーを変えずに誤りを返す。
//
// 取り出しの失敗だけでは、中身の欠けたソースに気づけない git の版がある。
// git 2.43.0 の git checkout は、コミットの指すツリー（根のツリー）のオブジェクトが無いと、
// "Could not read" を出して何も取り出さず、終了コードは 0 である。git 2.53.0 では 128 になる（#623、#638）。
// 下のディレクトリのツリーとファイルの中身が無いときは、どちらの版でも失敗を返すので、根のツリーだけを確かめる。
func (s *syncer) checkoutWhole(ctx context.Context, src, commit string) error {
	if _, err := s.git(ctx, src, "cat-file", "-e", commit+"^{tree}"); err != nil {
		return fmt.Errorf("コミット %s のツリーが読めない: %w", commit, err)
	}
	return s.checkout(ctx, src, commit)
}

// fetchOne は、t の目的のコミットを src に 1 コミットだけ取得し、そのハッシュを返す（Checkout の doc の手順）。
func (s *syncer) fetchOne(ctx context.Context, src string, t *target, local []string) (string, error) {
	if err := s.openSource(ctx, src, t.spec.Repo); err != nil {
		return "", err
	}
	// rev は目的のコミットのハッシュ、name は取得元に求める名前である。
	// タグとブランチは、ハッシュでなく名前で求める。ハッシュを名指しした取得に応じない取得元でも、名前なら 1 コミットだけを取得できる。
	rev, name := t.commit, t.commit
	if !t.pinned {
		var err error
		if rev, name, err = s.lookup(ctx, src, t.spec.Version); err != nil {
			return "", err
		}
		if rev == "" {
			s.logf("全履歴の取得に切り替える: 版 %q が取得元のタグにもブランチにも無く、完全なハッシュでもない", t.spec.Version)
			return s.fetchAll(ctx, src, t)
		}
	}
	if commit := s.commitOf(ctx, src, rev); commit != "" {
		return commit, nil
	}
	for _, dir := range local {
		if s.commitOf(ctx, dir, rev) == "" {
			continue
		}
		if err := s.fetchDepth1(ctx, src, dir, rev); err == nil {
			if commit := s.commitOf(ctx, src, rev); commit != "" {
				return commit, nil
			}
		}
	}
	if t.pinned {
		// 取得の失敗の理由が、取得元に届かないことか、1 コミットだけの取得に応じないことかを分けるために、先に届くかを確かめる。
		if _, _, err := s.lookup(ctx, src, t.spec.Version); err != nil {
			return "", err
		}
	}
	err := s.fetchDepth1(ctx, src, "origin", name)
	if err == nil {
		// lookup の後に取得元のタグやブランチが動いていれば、取得したほうのコミットを使う。
		if commit := s.commitOf(ctx, src, "FETCH_HEAD"); commit != "" {
			return commit, nil
		}
		err = fmt.Errorf("取得した %s がコミットを指さない", name)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	s.logf("1 コミットだけの取得ができないので、全履歴の取得に切り替える: %s", reason(err))
	return s.fetchAll(ctx, src, t)
}

// openSource は、src を、取得元（リモートの origin）が repo の git のリポジトリにする。
// 既にあれば、途中で止まった git の跡を消して使う。git のリポジトリとして読めなければ、消して作り直す。
func (s *syncer) openSource(ctx context.Context, src, repo string) error {
	if _, err := os.Stat(filepath.Join(src, ".git")); err == nil {
		removeLeftovers(src)
		url, err := s.git(ctx, src, "remote", "get-url", "origin")
		if err == nil && strings.TrimSpace(url) != repo {
			_, err = s.git(ctx, src, "remote", "set-url", "origin", repo)
		}
		if err == nil || ctx.Err() != nil {
			return err
		}
	}
	if err := os.RemoveAll(src); err != nil {
		return err
	}
	if err := os.MkdirAll(src, 0o750); err != nil {
		return err
	}
	if _, err := s.git(ctx, src, "init", "--quiet"); err != nil {
		return err
	}
	_, err := s.git(ctx, src, "remote", "add", "origin", repo)
	return err
}

// removeLeftovers は、src で動いていた git が途中で強制終了した跡を消す。次の 2 つである。
//
//   - .git/objects/pack/tmp_*: 受信の途中のパック。git は続きから受信せず、次の受信では別の名前で作るので、止まるたびに増える
//   - .git/*.lock: git が書き換えの間に置くロック。1 コミットだけの取得の途中で止まると shallow.lock が、
//     取り出しの途中で止まると index.lock が残り、次の git が失敗する
//
// 消せなくても、次の git が成り立つことも、誤りで理由を知らせることもあるので、ここでは誤りにしない。
func removeLeftovers(src string) {
	for _, pattern := range []string{filepath.Join("objects", "pack", "tmp_*"), "*.lock"} {
		files, _ := filepath.Glob(filepath.Join(src, ".git", pattern))
		for _, f := range files {
			_ = os.Remove(f)
		}
	}
}

// lookup は、取得元に問い合わせ（git ls-remote）、版 version をタグ、ブランチ、コミットの完全なハッシュの順に探す（resolve と同じ順）。
// rev は目的のコミットのハッシュ（注釈付きのタグは、たどった先のコミット）、name は取得元に求める名前（参照の名前かハッシュ）である。
// どれでもなければ（短縮したハッシュ、main~1 のような書き方、無い版）、rev を空で返す。
// 取得元に届かなければ誤りを返す。
func (s *syncer) lookup(ctx context.Context, src, version string) (rev, name string, err error) {
	tag, branch := "refs/tags/"+version, "refs/heads/"+version
	const peeled = "^{}"
	out, err := s.git(ctx, src, "ls-remote", "--quiet", "--heads", "--tags", "origin", tag, tag+peeled, branch)
	if err != nil {
		return "", "", err
	}
	// ls-remote の引数は末尾の一致で絞る型なので、名前の全体が一致するものだけを使う。
	found := map[string]string{}
	for line := range strings.Lines(out) {
		if hash, ref, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
			found[ref] = hash
		}
	}
	switch {
	case found[tag+peeled] != "":
		return found[tag+peeled], tag, nil
	case found[tag] != "":
		return found[tag], tag, nil
	case found[branch] != "":
		return found[branch], branch, nil
	case fullHash.MatchString(version):
		return version, version, nil
	}
	return "", "", nil
}

// commitOf は、dir のリポジトリで rev が指すコミットのハッシュを返す。dir にリポジトリが無いか、rev がコミットを指さなければ空を返す。
func (s *syncer) commitOf(ctx context.Context, dir, rev string) string {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return ""
	}
	out, err := s.git(ctx, dir, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// fetchDepth1 は、from（リモートの名前かリポジトリのパス）の name（参照の名前かコミットのハッシュ）を、履歴を除いて src に取得する。
//
// git の設定を 2 つ替える。
//
//   - 受信したものを、数によらず 1 つのパックにさせる（unpackLimit）。既定では 100 個未満のオブジェクトを受信しながら 1 つずつ書くので、
//     途中で止まると、コミットはあるが中身の欠けたソースが残る。パックは、すべて受信してから使えるようになる。
//     fetch と transfer の両方を渡すのは、両方が設定にあるときにどちらを優先するかに頼らないためである
//   - git fetch が終わった後に裏で動く自動の整理（gc）を止める。動いていると、次の Checkout の removeLeftovers がその途中のファイルを消す
func (s *syncer) fetchDepth1(ctx context.Context, src, from, name string) error {
	command := []string{"-c", "fetch.unpackLimit=1", "-c", "transfer.unpackLimit=1", "-c", "gc.auto=0", "-c", "maintenance.auto=false", "fetch"}
	return s.receive(ctx, src, command, "--depth", "1", "--no-tags", from, name)
}

// fetchAll は、全履歴の取得（fetchTo）と、Sync と同じ版の解決（resolve）で、t の目的のコミットを src に取得し、そのハッシュを返す。
// 1 コミットだけの取得ができないとき（短縮したハッシュ、ハッシュを名指しした取得に応じない取得元）に使う。
//
// 1 コミットだけを取得してあるリポジトリは、fetchTo の git fetch では古い履歴が増えず、古いコミットを探せない。
// 何も取り出していないリポジトリ（作ったばかりか、前の取得が途中で止まったもの）には、残すものが無い。
// どちらも、消して fetchTo に clone させる。
func (s *syncer) fetchAll(ctx context.Context, src string, t *target) (string, error) {
	_, err := os.Stat(filepath.Join(src, ".git", "shallow"))
	if err == nil || s.commitOf(ctx, src, "HEAD") == "" {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err := os.RemoveAll(src); err != nil {
			return "", err
		}
	}
	if _, err := s.fetchTo(ctx, src, t); err != nil {
		return "", err
	}
	return s.resolve(ctx, src, t)
}

// Start は、cmd を、Sync が git と go を起動するのと同じ形で起動する。
// 子プロセスを別のプロセスグループにし、呼び出したプロセスが終わったら（SIGKILL で終わったときも）SIGKILL を受け取るようにし、
// cmd を作った ctx が終わったらプロセスグループ全体へ SIGKILL を送る（Linux の場合。procattr_linux.go の start）。
// cmd.Wait は呼び出し側が呼ぶ。
func Start(cmd *exec.Cmd) error {
	return start(cmd)
}

// StartTerm は、Start の、呼び出したプロセスが終わったときと取り消しのときのシグナルを SIGKILL から SIGTERM にしたものである。
// 取り消しでは、cmd.WaitDelay を過ぎても終わらなければ、os/exec が子プロセスを SIGKILL で止める。
// シグナルを受けて後始末をする子プロセスに使う。
// tree-sitter の拡張機能が C コンパイラを起動するのに使う（FR-142）。gcc の driver は SIGKILL では一時ファイル（/tmp の cc*.s）を消せないが、
// SIGTERM では消す（PR #282 のレビューで確かめた）。cmd.Wait は呼び出し側が呼ぶ。
func StartTerm(cmd *exec.Cmd) error {
	return startTerm(cmd)
}
