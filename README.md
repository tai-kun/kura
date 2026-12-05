# Kura

**restic** と **rclone** を基盤にした、暗号化・重複排除対応のクロスプラットフォームバックアップクライアントです。Wails v3 による軽量デスクトップ GUI と、systemd / cron 等のスケジューラから直接呼び出せるヘッドレス CLI を単一バイナリで提供します。

📖 **ドキュメントサイト**: https://tai-kun.github.io/kura/

---

## 主な特長

- **完全暗号化と重複排除**: `restic` によるクライアント側暗号化（AES-256-CTR + Poly1305）とブロック単位の重複排除。保存先（ローカルストレージ・Google ドライブ等）には暗号化済みチャンクのみが書き込まれます。
- **アプリ非依存の復旧**: Kura 本体が手元になくても、標準の `restic` / `rclone` コマンドとパスワードだけでいつでも復元できる「アプリ非依存リカバリーシート」を生成できます。
- **耐量子 TLS（PQ-TLS）対応チェック**: 環境ヘルスチェックにより、`rclone` の Go ランタイムが ML-KEM（耐量子ハイブリッド鍵交換）対応 TLS を備えているかを自動診断します。
- **モダンな UI/UX（React 19 + `@ui-sdk/react`）**: `useEffect` を排除した宣言的データフロー、楽観的 UI、段階的開示（Progressive Disclosure）、仮想化リスト（Virtualization）、フォーカストラップを備えています。
- **高い堅牢性**: 冪等な実行制御、サーキットブレーカー、バックプレッシャー、単一フライト結合（Request Coalescing）、Fail-Closed な認可・設定パースをバックエンドに組み込んでいます。

---

## スクリーンショット

### ダッシュボード
プロファイルごとの保存先ステータス、前回実行・次回予定、ワンクリック実行とマウント状態を一覧表示します。

![ダッシュボード](docs/images/dashboard.png)

### リストア・差分比較
スナップショット一覧から任意時点のファイルツリーを検索・選択して復元できるほか、FUSE マウントによる直接参照やスナップショット間差分比較に対応しています。

![リストア・差分](docs/images/restore.png)

### プロファイル管理
ローカル基準設定とクラウド追加保存先（選択・保持ポリシー継承対応）、Dry-Run プレビュー、TOML 形式のインポート／エクスポートを提供します。

![プロファイル管理](docs/images/profiles.png)

### ログ・環境診断
`restic` / `rclone`（PQ-TLS 対応状況）/ `fusermount3` / スケジューラのヘルスチェック、匿名化オプション付き診断 ZIP 出力、アプリ非依存リカバリーシート生成を行えます。

![ログ・環境診断](docs/images/diagnostics.png)

---

## 技術スタック

| レイヤー | 採用技術 |
| --- | --- |
| バックエンド | Go 1.27 / Wails v3 / Hexagonal Architecture / SQLite (`modernc.org/sqlite`) / Minisign |
| フロントエンド | React 19 / `@ui-sdk/react` / TypeScript 7 / Vite+ (Rolldown, Vitest, Oxlint, Oxfmt) |
| バックアップ基盤 | `restic` / `rclone` / `fuse3` (`fusermount3`) |

---

## クイックスタート

### 前提パッケージ（Debian / Ubuntu）

```bash
sudo apt-get update
sudo apt-get install -y restic rclone fuse3
```

デスクトップ GUI をビルドする場合は追加で GTK4 / WebKitGTK 6.0 開発パッケージが必要です。

```bash
sudo apt-get install -y gcc pkg-config libgtk-4-dev libwebkitgtk-6.0-dev
```

### ビルドと実行

```bash
# フロントエンドのビルド
cd frontend
pnpm install --frozen-lockfile
pnpm run build
cd ..

# GUI + CLI 統合バイナリのビルド
go build -o kura .
./kura version

# ヘッドレス CLI 専用ビルド（GTK/WebKit 不要）
go build -tags headless -o kura-headless .
```

### CLI サブコマンド

```bash
# 指定プロファイル・ターゲットのバックアップを実行
kura run --profile work-docs --target local-ssd --trigger manual

# メンテナンス（prune または check）を実行
kura maintain --profile work-docs --target local-ssd --mode check

# 環境ヘルスチェック（JSON 出力）
kura check-env

# 診断バンドル ZIP の生成（パス・ユーザー名の匿名化対応）
kura diag --out /tmp/kura-diag.zip --anonymize

# restic 向けパスワードヘルパー
kura password-helper --profile work-docs --target local-ssd
```

---

## 開発・テスト

```bash
# バックエンドテスト（競合検出・プロパティベーステスト含む）
go test -race ./...
go vet ./...

# フロントエンド検証（フォーマット・Lint・型検査・テスト・ビルド）
cd frontend
pnpm run fmt:check
pnpm run lint
pnpm run typecheck
pnpm run test
pnpm run build
```

詳細な設計仕様は [docs/spec.md](docs/spec.md) および [ドキュメントサイト](https://tai-kun.github.io/kura/) を参照してください。
