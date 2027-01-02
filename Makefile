# タスクランナー。`make` または `make help` でターゲットの一覧を表示する。

# make から起動するすべての go コマンドと、テストの中から起動する go build に -trimpath を渡す（#846）。
# 付けないと、Go はソースの絶対パスをビルドキャッシュの鍵に含め、同じソースを worktree の数だけコンパイルして保存する。
# 絶対パスの要るとき（デバッガーで追うときなど）は、`make test GOFLAGS=` のように打つと外れる。
export GOFLAGS := $(strip $(filter-out -trimpath,$(GOFLAGS)) -trimpath)

# 開発ツールはバージョンを固定し、`go run` で実行する。
# 初回の実行時だけ、ツールのビルドに数分かかる。
GOLANGCI_LINT_VERSION := v2.15.0
GOVULNCHECK_VERSION   := v1.9.0

GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
GOVULNCHECK   := go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)

BIN_DIR := bin
BINARY  := $(BIN_DIR)/vi-imitation
# MCP の中継コマンド。MCP のクライアントが標準入出力のサーバーとして起動する（FR-33）。
MCP_BRIDGE := $(BIN_DIR)/vi-imitation-mcp-bridge
# 標準の拡張機能。本体とは別の実行ファイルとして作る（NFR-01）。
EXTENSIONS := vi-imitation-ext-line vi-imitation-ext-script vi-imitation-ext-dap vi-imitation-ext-lsp vi-imitation-ext-acp vi-imitation-ext-mcp vi-imitation-ext-git vi-imitation-ext-finder vi-imitation-ext-filer vi-imitation-ext-formatter vi-imitation-ext-memusage vi-imitation-ext-colorizer
# cgo を使う標準の拡張機能。C コンパイラが要る。cgo を使うのはこれだけで、本体は CGO_ENABLED=0 で作る（NFR-02）。
# cgo の拡張機能（tree-sitter）は、glibc に動的にリンクする（NFR-01。2026-11-20 のオーナーの裁定、#277）。
# 利用者の手元でビルドしたパーサの共有ライブラリを dlopen で読む（FR-142）ためで、musl を静的にリンクした実行ファイルは dlopen を使えない。
# このため、ビルドしたマシンより古い glibc の環境（AlmaLinux 8 の glibc 2.28 など）と musl の環境（Alpine）では起動せず、
# そこでは構文の色付けを使えない。本体と、ほかの拡張機能は静的なままである（docs/measurements/nfr-dist.md）。
# markdown の描画の拡張機能も、文法を利用者の手元でビルドして dlopen で読む（FR-357。2026-12-04 のオーナーの裁定、#521）ので、同じく glibc に動的にリンクする。
#
# req: NFR-01
CGO_EXTENSIONS := vi-imitation-ext-treesitter vi-imitation-ext-markdown
VERSION :=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X github.com/piplupflipper/vi-imitation/internal/version.version=$(VERSION)

# 配布物（NFR-01、NFR-06）。ビルド済みの実行ファイルと宣言ファイルを 1 つのディレクトリと tar.gz にまとめる。
# 宣言ファイルのある拡張機能は extensions/<名前>/ に実行ファイルと並べ（FR-13）、
# 宣言ファイルの無い実行ファイル（スクリプトの実行環境）は本体と同じ階層に置く。
# 配布するのはビルド済みの実行ファイルだけなので、利用者は C コンパイラも Go も要しない。
# 設定に並べた tree-sitter のパーサを手元でビルドする機能（FR-142）を使うときだけ、git と C コンパイラが要る（NFR-06 の注）。
# 実行ファイルに静的にリンクするサードパーティのライセンスの文面は licenses/ に置く。
# herdr の中でポップアップとペインを開くための同梱のプラグインの宣言ファイルは herdr-plugin/ に置く。
# 利用者は herdr plugin link <配布物>/herdr-plugin で 1 回登録する（基本設計 1.3）。
# herdr app の中でペインを割るための mod は herdr-app-mod/ に置く。利用者は herdr app の mods/vi-imitation/ に写す（#440）。
#
# req: NFR-01, NFR-06
DIST_ROOT := dist
DIST_NAME := vi-imitation-$(VERSION)-$(shell go env GOOS)-$(shell go env GOARCH)
DIST_DIR  := $(DIST_ROOT)/$(DIST_NAME)
# 配布する実行ファイルのパッケージ。依存するモジュールのライセンスの文面を集めるのに使う。
DIST_PACKAGES := ./cmd/vi-imitation ./cmd/vi-imitation-mcp-bridge $(addprefix ./cmd/,$(EXTENSIONS) $(CGO_EXTENSIONS))
# 本体にまだつないでいないが、つなぐことが決まっているパッケージ。ライセンスの文面を集める対象に足す。
# internal/diff は go-udiff（BSD-3-Clause と MIT。LICENSE-BSD と LICENSE-MIT）を使い、本体の server から使う（基本設計 6.8）。
# 本体が import すると DIST_PACKAGES の依存に含まれるので、そのときにここから外してよい（残しても結果は変わらない）。
DIST_LICENSE_PACKAGES := $(DIST_PACKAGES) ./internal/diff
# Go のモジュールでなく、データを写して本体に入れたもののライセンスの文面。licenses/ の下に同じ並びで写す。
# 既定のアイコンの表（internal/ui の icons_default.go。FR-152）は、nvim-web-devicons と neo-tree.nvim（どちらも MIT）から写した。
# 色コードの着色の拡張機能の色の名前の表（cmd/vi-imitation-ext-colorizer の names_table.go。FR-260）は、Neovim（Apache-2.0）から写した。
DIST_DATA_LICENSES := internal/ui/licenses cmd/vi-imitation-ext-colorizer/licenses
# 配布物を起動して確かめるコンテナのイメージ。ビルド用の道具が無く、C の標準ライブラリが異なるものを選ぶ。
# 結果が docs/measurements/nfr-dist.md の記録と同じものを指すように、版のタグで固定する。
DIST_SMOKE_IMAGES := debian:13.7-slim almalinux:8.10-minimal alpine:3.24.1 busybox:1.36.1
# DIST_SMOKE_IMAGES のうち、glibc に動的にリンクした tree-sitter の拡張機能が起動して解析することまで確かめるイメージ。
# 残りのイメージ（古い glibc と musl）では、tree-sitter の拡張機能が起動しなくても失敗にしない（NFR-01）。
DIST_SMOKE_TREESITTER_IMAGES := debian:13.7-slim busybox:1.36.1
# markdown の描画の拡張機能のテストが使う tree-sitter-markdown の手元のリポジトリ（#522）。
# 文法はリポジトリに同梱しない（#521 の 2026-12-04 の裁定）ので、make markdown-grammar で 1 回だけ取得する（ネットワークを使う）。
# 取得してあれば、make check と make test は環境変数 VI_IMITATION_TEST_MARKDOWN_GRAMMAR でテストに渡す。無ければ、文法の要るテストは飛ぶ。
# コミットは拡張機能の既定の版（cmd/vi-imitation-ext-markdown の defaultGrammarVersion）と同じにする（TestMakefileGrammarCommit が確かめる）。
MARKDOWN_TEST_GRAMMAR_REPO   := https://github.com/tree-sitter-grammars/tree-sitter-markdown
MARKDOWN_TEST_GRAMMAR_COMMIT := 41ff24a6c775492c543b09228aeb98d1cd2b3a0f
MARKDOWN_TEST_GRAMMAR_DIR    ?= $(HOME)/.cache/vi-imitation-dev/tree-sitter-markdown
ifneq ($(wildcard $(MARKDOWN_TEST_GRAMMAR_DIR)/.git),)
export VI_IMITATION_TEST_MARKDOWN_GRAMMAR ?= $(MARKDOWN_TEST_GRAMMAR_DIR)
endif
# 構文のまとまりと見出しのテスト（cmd/vi-imitation-ext-treesitter の parseWith を使うテスト）が使う、同梱していない言語の文法（#379）。
# bash と Lua の予約語で閉じる形（fi、done、end）、改行で終わるノード、複数の alternative（elif、else）は、同梱の Go と JSON の文法に出てこない。
# 文法はリポジトリに同梱しない（#521 の 2026-12-04 の裁定）ので、make test-parsers で版を決めて取得し、C コンパイラで <名前>.so にビルドする（ネットワークを使う）。
# すべてビルドしてあれば、make check と make test は環境変数 VI_IMITATION_TEST_PARSERS でテストに渡す。無ければ、文法の要るテストは飛ぶ。
# yaml から dockerfile までは、折りたたみのクエリ（cmd/vi-imitation-ext-treesitter/queries/*/folds.scm）を同梱する言語である（#997）。
# 項目は「名前,取得元,コミット,文法のディレクトリ」で、コミットは各リポジトリのタグ
# （bash v0.25.1、python v0.25.0、typescript と tsx v0.23.2、lua v0.5.0、rust v0.24.2、c v0.24.2、yaml v0.7.2、toml v0.7.0、html v0.23.2、
# javascript v0.25.0、ini v1.4.0、make v1.1.1、dockerfile v0.2.0）のものである。
# テストに言語を足したら、ここにも足す（TestMakefileTestParsers が確かめる）。
TEST_PARSERS := \
	bash,https://github.com/tree-sitter/tree-sitter-bash,a06c2e4415e9bc0346c6b86d401879ffb44058f7,. \
	python,https://github.com/tree-sitter/tree-sitter-python,293fdc02038ee2bf0e2e206711b69c90ac0d413f,. \
	typescript,https://github.com/tree-sitter/tree-sitter-typescript,f975a621f4e7f532fe322e13c4f79495e0a7b2e7,typescript \
	lua,https://github.com/tree-sitter-grammars/tree-sitter-lua,10fe0054734eec83049514ea2e718b2a56acd0c9,. \
	rust,https://github.com/tree-sitter/tree-sitter-rust,77a3747266f4d621d0757825e6b11edcbf991ca5,. \
	c,https://github.com/tree-sitter/tree-sitter-c,b780e47fc780ddc8da13afa35a3f4ed5c157823d,. \
	yaml,https://github.com/tree-sitter-grammars/tree-sitter-yaml,7708026449bed86239b1cd5bce6e3c34dbca6415,. \
	toml,https://github.com/tree-sitter-grammars/tree-sitter-toml,64b56832c2cffe41758f28e05c756a3a98d16f41,. \
	html,https://github.com/tree-sitter/tree-sitter-html,5a5ca8551a179998360b4a4ca2c0f366a35acc03,. \
	tsx,https://github.com/tree-sitter/tree-sitter-typescript,f975a621f4e7f532fe322e13c4f79495e0a7b2e7,tsx \
	javascript,https://github.com/tree-sitter/tree-sitter-javascript,44c892e0be055ac465d5eeddae6d3e194424e7de,. \
	ini,https://github.com/justinmk/tree-sitter-ini,f0285fe577ad298ad79f8633e643ad60646e3027,. \
	make,https://github.com/tree-sitter-grammars/tree-sitter-make,5e9e8f8ff3387b0edcaa90f46ddf3629f4cfeb1d,. \
	dockerfile,https://github.com/camdencheek/tree-sitter-dockerfile,868e44ce378deb68aac902a9db68ff82d2299dd0,.
TEST_PARSERS_DIR ?= $(HOME)/.cache/vi-imitation-dev/test-parsers
comma := ,
TEST_PARSERS_LIBS := $(foreach p,$(TEST_PARSERS),$(TEST_PARSERS_DIR)/$(firstword $(subst $(comma), ,$(p))).so)
ifeq ($(words $(wildcard $(TEST_PARSERS_LIBS))),$(words $(TEST_PARSERS)))
export VI_IMITATION_TEST_PARSERS ?= $(TEST_PARSERS_DIR)
endif

.DEFAULT_GOAL := help

.PHONY: help
help: ## ターゲットの一覧を表示する
	@grep -E '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "} \
		{name[NR] = $$1; desc[NR] = $$2; if (length($$1) > w) w = length($$1)} \
		END {for (i = 1; i <= NR; i++) printf "  %-" w "s  %s\n", name[i], desc[i]}'

.PHONY: fmt
fmt: ## コードを整形する（gofumpt と goimports）
	$(GOLANGCI_LINT) fmt

.PHONY: fmt-check
fmt-check: ## 整形されていないファイルがあれば失敗する
	$(GOLANGCI_LINT) fmt --diff

.PHONY: typecheck
typecheck: ## 型チェックをする（テストコードを含む全パッケージをコンパイルし、go vet を実行）
	go build ./...
	go vet ./...

.PHONY: lint
lint: ## リントを実行する
	$(GOLANGCI_LINT) run

# パッケージごとのテストの時間の上限。go test の既定（10 分）では、CI の遅さで internal/editor が届きそうになった（#790）。
# CI で一番遅いパッケージが、この半分に近づいたら、延ばす前に遅いテストを測る（go test -json の Elapsed）。
TEST_TIMEOUT := 20m

.PHONY: test
test: ## テストを実行する（データ競合の検出つき）
	go test -race -cover -timeout $(TEST_TIMEOUT) ./...

.PHONY: tidy-check
tidy-check: ## go.mod と go.sum が整理済みでなければ失敗する
	go mod tidy -diff

.PHONY: vuln
vuln: ## 依存ライブラリの既知の脆弱性を調べる
	$(GOVULNCHECK) ./...

.PHONY: markdown-grammar
markdown-grammar: ## markdown の描画の拡張機能のテストが使う tree-sitter-markdown を取得する（ネットワークを使う。1 回だけ）
	@if [ -d "$(MARKDOWN_TEST_GRAMMAR_DIR)/.git" ]; then echo "$(MARKDOWN_TEST_GRAMMAR_DIR) は取得済み"; else \
		git init -q "$(MARKDOWN_TEST_GRAMMAR_DIR)" && \
		git -C "$(MARKDOWN_TEST_GRAMMAR_DIR)" fetch -q --depth 1 $(MARKDOWN_TEST_GRAMMAR_REPO) $(MARKDOWN_TEST_GRAMMAR_COMMIT) && \
		git -C "$(MARKDOWN_TEST_GRAMMAR_DIR)" checkout -q FETCH_HEAD || { rm -rf "$(MARKDOWN_TEST_GRAMMAR_DIR)"; exit 1; }; fi

.PHONY: test-parsers
test-parsers: ## tree-sitter の拡張機能のテストが使う、同梱していない言語の文法を取得してビルドする（ネットワークと C コンパイラを使う）
	@set -e; mkdir -p "$(TEST_PARSERS_DIR)"; \
	for p in $(TEST_PARSERS); do \
		name=$${p%%,*}; rest=$${p#*,}; repo=$${rest%%,*}; rest=$${rest#*,}; commit=$${rest%%,*}; sub=$${rest#*,}; \
		lib="$(TEST_PARSERS_DIR)/$$name.so"; stamp="$(TEST_PARSERS_DIR)/$$name.commit"; src="$(TEST_PARSERS_DIR)/src/$$name"; \
		if [ -f "$$lib" ] && [ "$$(cat "$$stamp" 2>/dev/null)" = "$$commit" ]; then echo "$$name は取得済み"; continue; fi; \
		rm -rf "$$src" "$$lib" "$$stamp"; \
		git init -q "$$src" && \
		git -C "$$src" fetch -q --depth 1 "$$repo" "$$commit" && \
		git -C "$$src" checkout -q FETCH_HEAD || { rm -rf "$$src"; exit 1; }; \
		dir="$$src/$$sub/src"; files="$$dir/parser.c"; \
		if [ -f "$$dir/scanner.c" ]; then files="$$files $$dir/scanner.c"; fi; \
		$(CC) -shared -fPIC -O2 -I "$$dir" -o "$$lib" $$files; \
		echo "$$commit" > "$$stamp"; echo "$$name をビルドした"; \
	done

.PHONY: progress
progress: ## 要件ごとの進捗（docs/progress.md）を生成する
	go run ./cmd/reqtrace

.PHONY: progress-check
progress-check: ## docs/progress.md が最新でなければ失敗する
	go run ./cmd/reqtrace -check

# 本体に埋め込む AI エージェント向けの文書（docs/agent/*.md）の一覧の部分を、コードの表から生成する（FR-172）。
# 設定の表、操作の表、Ex コマンドの表、拡張機能 API を変えたら make docs を打つ。打ち忘れると make docs-check（make check）が失敗する。
.PHONY: docs
docs: ## 本体に埋め込む文書（docs/agent/*.md）の一覧を生成する
	go generate ./docs

.PHONY: docs-check
docs-check: ## docs/agent/*.md の一覧がコードの表とずれていれば失敗する
	go run ./cmd/docgen -check

# 行番号の参照と、文章の規約（docs/conventions/writing-conventions.md）が禁止する語を検出する（#859）。
# 検査しない文書は cmd/docslint の excluded に並べる。
.PHONY: docs-lint
docs-lint: ## 文章の規約に反する語と行番号の参照が文書にあれば失敗する
	go run ./cmd/docslint

# internal/editor の受け手を *Editor から session へ移す間（#1251）の検査である。許すものは cmd/sessioncheck の allowed に並べる。
.PHONY: session-check
session-check: ## internal/editor の session のメソッドが、読み込んでいる client に依存する処理を新しく使えば失敗する
	go run ./cmd/sessioncheck

.PHONY: check
check: fmt-check typecheck lint test tidy-check session-check progress-check docs-check docs-lint ##コミット前の検査を全て実行する（CI と同じ内容）

# 生成物を作るターゲットは、実行するコマンドの代わりに、段階の名前を表示する。dist は、できたもののパスも表示する（#1048）。
# 失敗したコマンドのエラーは、そのまま表示される。実行するコマンドも見るときは、V=1 を渡す（例: `make dist V=1`）。
# 下のターゲットのレシピで echo に付けた @ は、V=1 のときに echo のコマンドを表示しないためのものである。
ifneq ($(V),1)
.SILENT: build dist dist-check dist-smoke install
endif

# 本体を CGO_ENABLED=0 で作る（NFR-02）。make build-check が検査する。
# 本体はシンボルとデバッグ情報を削らずに作る（-ldflags に -s -w を足さない）。デバッガーで変数を読めるようにするためである。
# 実行ファイルの大きさは努力目標で（要件定義の NFR-05 の注）、make build-check がこの形の大きさをログに出す。
#
# req: NFR-02
.PHONY: build
build: ## 本体、MCP の中継コマンド、標準の拡張機能の実行ファイルを bin/ に作る
	@echo "build: 本体と MCP の中継コマンド"
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) ./cmd/vi-imitation
	# ポップアップの中の EDITOR に 1 語で入れる、-remote を付けて起動する名前（FR-343。cmd/vi-imitation の remote.go）。
	ln -sfn vi-imitation $(BIN_DIR)/vi-imitation-remote
	# ポップアップの中の EDITOR と VISUAL に 1 語で入れる、-remote-tab を付けて起動する名前（FR-355。同じく remote.go）。
	ln -sfn vi-imitation $(BIN_DIR)/vi-imitation-remote-tab
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(MCP_BRIDGE) ./cmd/vi-imitation-mcp-bridge
	@echo "build: 標準の拡張機能（$(words $(EXTENSIONS) $(CGO_EXTENSIONS)) 個）"
	for e in $(EXTENSIONS); do CGO_ENABLED=0 go build -trimpath -o $(BIN_DIR)/$$e ./cmd/$$e || exit 1; done
	for e in $(CGO_EXTENSIONS); do CGO_ENABLED=1 go build -trimpath -o $(BIN_DIR)/$$e ./cmd/$$e || exit 1; done

.PHONY: build-check
build-check: build ## make build の生成物を検査する（本体の静的リンクと CGO_ENABLED=0 など。NFR-02）。本体の大きさはログに出すだけで、判定しない
	VI_IMITATION_BUILD_DIR=$(abspath $(BIN_DIR)) go test -count=1 -v ./internal/distcheck

# 起動から最初の画面までの時間と本体の RSS を、make build の本体で測る（NFR-05）。
# テストの実行ファイルは -race と -cover の計測を含むので測らない。測り方は docs/measurements/nfr05-footprint.md に合わせる。
# 他のテストと CPU を取り合わないよう、このテストだけを単独で実行する。
.PHONY: footprint-check
footprint-check: build ## make build の本体の起動時間と RSS を検査する（10,000 行のファイルで 20 回の中央値。NFR-05）
	VI_IMITATION_BUILD_DIR=$(abspath $(BIN_DIR)) go test -count=1 -v -run '^TestFootprintInPTY$$' ./cmd/vi-imitation

.PHONY: dist
dist: build ## 配布物を dist/ に作る（実行ファイルと宣言ファイルのディレクトリと tar.gz。NFR-01）
	@echo "dist: 実行ファイルと宣言ファイルをコピー"
	rm -rf $(DIST_ROOT)
	mkdir -p $(DIST_DIR)/extensions $(DIST_DIR)/licenses/go $(DIST_DIR)/herdr-plugin $(DIST_DIR)/herdr-app-mod
	cp $(BINARY) $(MCP_BRIDGE) config.example.jsonc $(DIST_DIR)/
	ln -s vi-imitation $(DIST_DIR)/vi-imitation-remote
	ln -s vi-imitation $(DIST_DIR)/vi-imitation-remote-tab
	cp internal/mux/herdr-plugin/herdr-plugin.toml $(DIST_DIR)/herdr-plugin/
	cp internal/mux/herdr-app-mod/main.js internal/mux/herdr-app-mod/mod.json $(DIST_DIR)/herdr-app-mod/
	for e in $(EXTENSIONS) $(CGO_EXTENSIONS); do \
		if [ -f cmd/$$e/manifest.json ]; then \
			d=$(DIST_DIR)/extensions/$${e#vi-imitation-ext-}; \
			mkdir -p $$d && cp $(BIN_DIR)/$$e cmd/$$e/manifest.json $$d/ || exit 1; \
		else \
			cp $(BIN_DIR)/$$e $(DIST_DIR)/ || exit 1; \
		fi; \
	done
	@echo "dist: ライセンスの文面を収集"
	cp $$(go env GOROOT)/LICENSE $$(go env GOROOT)/PATENTS $(DIST_DIR)/licenses/go/
	go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' $(DIST_LICENSE_PACKAGES) | sort -u | \
		while read -r p d; do \
			mkdir -p $(DIST_DIR)/licenses/$$p && cp $$d/LICENSE* $(DIST_DIR)/licenses/$$p/ || exit 1; \
		done
	for d in $(DIST_DATA_LICENSES); do cp -R $$d/. $(DIST_DIR)/licenses/ || exit 1; done
	@echo "dist: tar.gz に圧縮"
	tar -C $(DIST_ROOT) -czf $(DIST_DIR).tar.gz $(DIST_NAME)
	@echo "created: $(DIST_DIR)/vi-imitation"
	@echo "created: $(DIST_DIR).tar.gz"

.PHONY: dist-check
dist-check: dist ## 配布物の形を検査する（宣言ファイルの command が実行ファイルを指し、静的にリンクされていること）
	@echo "dist-check: 配布物の形を検査"
	VI_IMITATION_DIST_DIR=$(abspath $(DIST_DIR)) go test -count=1 ./internal/distcheck

.PHONY: dist-smoke-images
dist-smoke-images: ## make dist-smoke のイメージを取得する（取得の失敗は 1 回だけ再試行する）
	for img in $(DIST_SMOKE_IMAGES); do docker pull -q $$img || { sleep 10; docker pull -q $$img; } || exit 1; done

.PHONY: dist-smoke
dist-smoke: dist ## ビルド用の道具の無いコンテナで配布物を起動する（Docker が要る。NFR-01、NFR-06）
	@echo "dist-smoke: コンテナで配布物を起動"
	for img in $(DIST_SMOKE_IMAGES); do \
		echo "== $$img"; \
		ts=0; case " $(DIST_SMOKE_TREESITTER_IMAGES) " in *" $$img "*) ts=1 ;; esac; \
		docker run --rm --network none -e SMOKE_TREESITTER=$$ts \
			-v $(abspath $(DIST_DIR)):/opt/vi-imitation:ro \
			-v $(abspath internal/distcheck/testdata/smoke.sh):/smoke.sh:ro \
			$$img /bin/sh /smoke.sh /opt/vi-imitation || exit 1; \
	done

# 配布物を置く場所（#594）。配布物は版ごとのディレクトリに写し、current の symlink を最後に張り替える。
# 古い版のディレクトリは消さないので、current を前の版へ張り直せば戻せる。
# 同じ場所には、利用者の拡張機能（extensions/）と、手元でビルドした tree-sitter と markdown の文法も置かれる。
# このため uninstall は用意しない（ディレクトリごと消すと、それらも消える）。
INSTALL_DIR ?= $(or $(XDG_DATA_HOME),$(HOME)/.local/share)/vi-imitation
# vi-imitation という名前で起動できるように、本体への symlink を置くディレクトリ（#635）。
# symlink は current を通して本体を指すので、次の install で current を張り替えれば新しい版を起動する。
# 空にすると（make install LINK_DIR=）symlink を置かない。
LINK_DIR ?= $(HOME)/.local/bin
# 配布物は cp -R -P で写す（#660）。-P で symlink（vi-imitation-remote など）をたどらずに symlink のまま写す。
# 所有者、タイムスタンプ、拡張属性は写さない。cp -a はそれらの保持も試み、VM の上で所有権を保持できずに失敗したという報告があった。
# 新しいファイルのモードは、写す元のモードから umask の分を落としたものになり、実行の権限は残る。

.PHONY: install
install: dist ## 配布物を INSTALL_DIR（既定は ~/.local/share/vi-imitation）に写して current を張り替え、LINK_DIR（既定は ~/.local/bin）に本体の symlink を置く
	@if [ -n "$(LINK_DIR)" ] && [ -e "$(LINK_DIR)/vi-imitation" ] && [ ! -L "$(LINK_DIR)/vi-imitation" ]; then \
		echo "$(LINK_DIR)/vi-imitation が symlink でないので上書きしない（消すか、LINK_DIR を変えるか、LINK_DIR= で置かずに済ませる）" >&2; \
		exit 1; \
	fi
	mkdir -p $(INSTALL_DIR)
	rm -rf $(INSTALL_DIR)/$(DIST_NAME)
	cp -R -P $(DIST_DIR) $(INSTALL_DIR)/$(DIST_NAME)
	ln -sfn $(DIST_NAME) $(INSTALL_DIR)/current
	@echo "installed: $(INSTALL_DIR)/current -> $(DIST_NAME)"
	@if [ -n "$(LINK_DIR)" ]; then \
		mkdir -p "$(LINK_DIR)" && \
		ln -sfn "$(abspath $(INSTALL_DIR))/current/vi-imitation" "$(LINK_DIR)/vi-imitation" && \
		echo "linked: $(LINK_DIR)/vi-imitation -> $(abspath $(INSTALL_DIR))/current/vi-imitation"; \
	fi

.PHONY: run
run: ## ビルドせずに実行する
	go run ./cmd/vi-imitation

.PHONY: hooks
hooks: ## コミット前に make check を実行する Git フックを有効にする
	git config core.hooksPath .githooks

.PHONY: clean
clean: ## ビルドの生成物を削除する
	rm -rf $(BIN_DIR) $(DIST_ROOT)
