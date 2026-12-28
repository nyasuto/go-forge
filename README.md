# GoForge

UNIXコマンドをGoでゼロから再実装するプロジェクト。標準ライブラリのみ使用、外部依存ゼロ。

## ツール一覧

| ツール | 説明 |
|--------|------|
| `gf-cat` | ファイル結合・表示（行番号付き表示対応） |
| `gf-head` | 先頭行の表示 |
| `gf-tail` | 末尾行の表示 |
| `gf-wc` | 行・単語・バイト数カウント |
| `gf-grep` | パターン検索（正規表現対応） |
| `gf-sort` | 行ソート（数値・逆順・重複除去） |
| `gf-uniq` | 重複行の除去・カウント |
| `gf-cut` | フィールド・文字位置の切り出し |
| `gf-sed` | ストリームエディタ（置換・削除） |
| `gf-find` | ファイル検索（名前・型・サイズ） |
| `gf-xargs` | 標準入力からコマンド実行 |
| `gf-tee` | 出力の分岐（stdout + ファイル） |
| `gf-diff` | ファイル差分（Myers algorithm、カラー・単語diff） |
| `gf-tree` | ディレクトリツリー表示（サイズ集計対応） |
| `gf-jq` | JSONプロセッサ（パス・パイプ・select・keys/values・JSON Lines） |
| `gf-hexdump` | バイナリ16進ダンプ（カラー色分け） |
| `gf-claude-quota` | Claude Code使用量モニター（statusLine統合） |

全ツールがstdin/stdoutパイプに対応し、UNIXパイプラインで連携動作します。

## ビルド・テスト

```bash
# 全ツールをビルド
make build

# 全ツールのテスト実行
make test

# テスト + 静的解析
make quality

# 個別ツールのビルド
cd cmd/gf-cat && go build -o gf-cat .
```

## 要件

- Go 1.27+
- 外部依存なし（標準ライブラリのみ）

## プロジェクト構成

```
goforge/
├── Makefile
├── go.work
└── cmd/
    └── gf-xxx/          # 各ツール（独立Goモジュール）
        ├── go.mod
        ├── main.go
        └── main_test.go
```

各ツールは独立したGoモジュールとして実装されており、個別に `go build` 可能です。

## 使用例

```bash
# ファイル検索 → パターン抽出 → 行数カウント
gf-find . -name "*.go" | gf-xargs gf-grep "func" | gf-wc -l

# 頻度ランキング
gf-cat access.log | gf-cut -d' ' -f1 | gf-sort | gf-uniq -c | gf-sort -rn | gf-head -n 10

# JSON処理
gf-cat data.json | gf-jq '.users[] | select(.age > 20) | .name'

# JSON Lines（1行1件のJSON）の集計。-r は文字列を引用符なしで出力
gf-jq -r 'select(.level == "error") | .code' events.jsonl | gf-sort | gf-uniq -c

# JSON Lines を絞り込んで JSON Lines のまま保存。-c は1件を1行で出力
gf-jq -c 'select(.level == "error")' events.jsonl > errors.jsonl

# ディレクトリサイズ集計
gf-tree --du -L 2 ./src

# バイナリ解析
gf-hexdump -n 64 --color binary.dat
```

### `gf-jq` の動作

- 入力に並ぶ JSON を 1 件ずつ処理します。空の入力は、何も出さずに成功（終了コード 0）です。
- フィルターが合わない値は、エラーを出して飛ばし、次へ進みます。壊れた JSON に当たると、そのファイルはそこで止め、次のファイルへ進みます。どちらも終了コードは 1 です。
- ないキーや `null` を `.key` や `.[N]` でたどった結果は `null` です。`.[]`、`keys`、`values` を `null` に使うとエラーです。
- 数値は入力に書かれた桁と書き方のまま出します。`select` は書き方ではなく値で、桁を丸めずに比べます。`1` と `1.0` は `select` では等しく、出力を `gf-uniq` で数えると別になります。
- 結果を書き込めないときは、残りの入力を読まずに終了コード 1 で終わります。
- `-r` と `-c` はフィルターより前に、`-r -c` と分けて書きます。

## ライセンス

MIT
