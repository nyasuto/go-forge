# GoForge — CLAUDE.md

## プロジェクト概要

UNIXコマンドをGoで再実装する学習プロジェクト。使い方は `README.md`、未着手の作業は GitHub Issues にある。
`docs/archive/` は過去の記録なので、現状の根拠や作業の指示として使わない。

## ディレクトリ構成

```
goforge/
├── CLAUDE.md          # このファイル（プロジェクトルール + サイン）
├── README.md          # ツール一覧と使い方
├── Makefile           # ビルド・テスト・品質チェック
├── integration_test.sh # ツールをパイプでつなぐテスト（先に make build）
├── go.work            # Go workspace
├── .github/go-version # CI で使う Go の版
├── docs/archive/      # 役目を終えた文書
└── cmd/
    └── gf-xxx/        # 各ツール（独立モジュール）
        ├── go.mod
        ├── main.go
        └── main_test.go
```

## ビルド・テスト

```bash
# 特定ツールのテスト（ツールのディレクトリで実行）
cd cmd/gf-xxx && go test -v ./...

# 特定ツールのビルド
cd cmd/gf-xxx && go build -o gf-xxx .

# 全ツールテスト・品質チェック（プロジェクトルートで実行）
make test
make quality

# パイプ連携テスト（ビルド済みのバイナリを使う）
make build && bash integration_test.sh
```

Go を上げるときは `.github/go-version`、`go.work`、各ツールの `go.mod` を合わせて直す。

## コミットポリシー

- mainブランチに直接コミットしてよい
- Conventional Commits形式: `feat(gf-xxx): 変更内容`
- 1タスク完了ごとに1コミット
- `git add .` でOK

## 実装ルール

- 外部依存ゼロ（標準ライブラリのみ）
- `flag` パッケージでCLI引数パース
- テーブルドリブンテスト必須（正常系3+、異常系2+、エッジケース2+）
- stdin/stdout パイプ対応
- エラーはstderr、終了コード: 成功=0, エラー=1, 使用法エラー=2
- 引数なし or `-` → stdin読み取り

## 新しいツールを追加する手順

1. `cmd/gf-xxx/` ディレクトリ作成
2. `go mod init gf-xxx` で独立モジュール初期化
3. `main.go` + `main_test.go` 作成
4. `go.work` に `./cmd/gf-xxx` を追加
5. 実装 → テスト → コミット

---

## サイン（次回の自分への注意書き）

<!-- 作業で学んだことをここに追記する -->
