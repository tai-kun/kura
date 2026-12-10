# Kura

**restic** と **rclone** を基盤にした、暗号化・重複排除対応のクロスプラットフォームバックアップクライアントです。Wails v3 による軽量デスクトップ GUI と、systemd / cron 等のスケジューラから直接呼び出せるヘッドレス CLI を単一バイナリで提供します。

📖 **ドキュメントサイト**: https://tai-kun.github.io/kura/

---

## 主な特長

- **ローカルファースト + 暗号化クラウドミラー**: 手元のパソコン・外付けドライブに単一の `restic` リポジトリを保持し、Google ドライブへは暗号化済みリポジトリを `rclone sync` で自動ミラーします。普段のバックアップ・復元・差分比較はローカルで完結するためクラウド API のレート制限やタイムアウトを受けにくく、ローカル消失時は「Google ドライブから取得（`rclone copy`）」で安全に復旧できます。
- **完全暗号化と重複排除**: `restic` によるクライアント側暗号化（AES-256-CTR + Poly1305）とブロック単位の重複排除。保存先（ローカルストレージ・Google ドライブ）には暗号化済みチャンクのみが書き込まれます。
- **アプリ非依存の復旧**: Kura 本体が手元になくても、標準の `restic` / `rclone` コマンドとパスワードだけでいつでも復元できる「アプリ非依存リカバリーシート」を生成できます。
- **耐量子 TLS（PQ-TLS）対応チェック**: 環境ヘルスチェックにより、`rclone` の Go ランタイムが ML-KEM（耐量子ハイブリッド鍵交換）対応 TLS を備えているかを自動診断します。
- **モダンな UI/UX（SolidJS v2 + `@ui-sdk/solid`）**: シグナルベースの細粒度リアクティビティ、段階的開示（Progressive Disclosure）、仮想化リスト（Virtualization）、リサイズ可能な分割ペイン、フォーカストラップを備えています。
- **高い堅牢性**: 冪等な実行制御、サーキットブレーカー、バックプレッシャー、単一フライト結合（Request Coalescing）、Fail-Closed な認可・設定パース・同期削除ガードをバックエンドに組み込んでいます。

---

## スクリーンショット

### ホーム
バックアップ設定ごとのローカル保存先・Google ドライブ同期のステータス、前回実行・次回予定、「今すぐバックアップ」／「今すぐ同期」のワンクリック実行とマウント状態を一覧表示します。

![ホーム](docs/images/dashboard.png)

### 復元・比較
ローカルリポジトリのスナップショット一覧から任意時点のファイルを 3 モード（ファイル名・パス・拡張子）で絞り込み・復元できるほか、リサイズ可能な分割ペイン、中間省略パス表示、番号付き 2 時点差分比較、FUSE マウント、災害復旧向けの「Google ドライブから取得」に対応しています。

![復元・比較](docs/images/restore.png)

### バックアップ設定
ローカルを基本の保存先（ファイル選択・`.gitignore` 連動・GFS 保持ポリシー）とし、Google ドライブを暗号化ミラー（同期スケジュール・帯域上限）として構成できます。対象ファイルの事前確認（Dry-Run）、古い履歴の削除予定確認、TOML 形式のインポート／エクスポートを提供します。

![バックアップ設定](docs/images/profiles.png)

### 履歴・診断
リサイズ・列フィルター・日付範囲カレンダー・選択削除に対応した実行履歴と詳細ログ、`restic` / `rclone`（PQ-TLS 対応状況）/ `fusermount3` / スケジューラのヘルスチェック、匿名化オプション付き診断 ZIP 出力、アプリ非依存リカバリーシート生成を行えます。

![履歴・診断](docs/images/diagnostics.png)

---

## 技術スタック

| レイヤー | 採用技術 |
| --- | --- |
| バックエンド | Go 1.27 / Wails v3 / Hexagonal Architecture / SQLite (`modernc.org/sqlite`) / ML-DSA-87 (FIPS 204) |
| フロントエンド | SolidJS v2 (`solid-js` / `@solidjs/web`) / `@ui-sdk/solid` / TypeScript 7 / Vite+ (Rolldown, Vitest, Oxlint, Oxfmt) |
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

### ビルドと実行（mise 推奨）

[`mise`](https://mise.jdx.dev/) を導入していれば、Go・Node.js・pnpm・`golangci-lint` の準備から単一バイナリの生成までワンコマンドで完結します。

```bash
# ツール一式（Go / Node / pnpm / golangci-lint）を導入
mise install

# 依存パッケージを取得
mise run setup

# フロントエンド埋め込み済みの GUI + CLI 単一バイナリを生成（dist/kura）
mise run build

# ヘッドレス CLI 専用バイナリを生成（GTK/WebKit・フロントエンド不要、dist/kura-headless）
mise run build:headless
```

### CLI サブコマンド

```bash
# 指定プロファイル・ターゲットのバックアップ（または Google ドライブ同期）を実行
kura run --profile work-docs --target local-ssd --trigger manual

# メンテナンス（prune または check）を実行
kura maintain --profile work-docs --target local-ssd --mode check

# 環境ヘルスチェック（--json で JSON 出力）
kura check-env --json

# 診断バンドル ZIP の生成（パス・ユーザー名の匿名化対応）
kura diag --out /tmp/kura-diag.zip --anonymize-paths

# restic 向けパスワードヘルパー
kura password-helper --key kura:profile:work-docs:local-ssd
```

---

## 開発・テスト

```bash
# フォーマット・Lint・型検査・脆弱性診断・Go/Frontend テスト・ヘッドレスビルドを一括検証
mise run check

# 自動フォーマット（Go gofmt -s + Frontend Oxfmt）
mise run fmt

# 個別実行
mise run lint
mise run test
mise run dev        # フロントエンド開発サーバー起動
mise run doctor     # OS 依存パッケージ診断
mise run docs          # GitHub Pages 向け Blume ドキュメントサイトビルド（website/dist/）
mise run docs:dev      # Blume ドキュメント開発サーバー起動
mise run docs:validate # Blume ドキュメント検証（strict モード）
```

詳細な設計仕様は [docs/spec.md](docs/spec.md) および [ドキュメントサイト](https://tai-kun.github.io/kura/) を参照してください。
