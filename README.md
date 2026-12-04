# Software Factory on GKE

**English summary** — A deployable demo for the Zenn series "Google Cloud で作るソフトウェアファクトリー".
It runs Claude Code and Antigravity CLI sessions as [Agent Substrate](https://github.com/agent-substrate/substrate)
actors on GKE. Each session lives in its own gVisor sandbox and is suspended to a snapshot when it goes idle
(0 vCPU; the snapshot stays on the node and is copied to Cloud Storage). It resumes with its screen, processes and
conversation intact: in about 0.3 s while the snapshot is on the node, or in 1.6–1.8 s from Cloud Storage (the
first restore on a brand-new node can take several seconds). The default cluster (4 × n2d-standard-4) shares 10
workers among 100 sessions, and the console's floor view hands ten Claude Code agents separate tasks at once. Agents
hold no credentials: Substrate egress swaps a placeholder for an actor JWT, and a model gateway calls the Agent
Platform with Workload Identity. `make up` deploys everything into your own project.

---

コーディングエージェント（Claude Code と Antigravity CLI）を、GKE 上の Agent Substrate で動かすデモです。
Web コンソールでエージェントハーネス（Claude Code / Antigravity CLI）を選び、ブラウザ内の対話型ターミナルから直接指示を入力できます。
一定時間操作がないセッションは自動で一時停止（0 vCPU）し、次のキー入力で再開します（スナップショットがノードに残っていれば約 0.3 秒、Cloud Storage から復元する場合は 1.6〜1.8 秒。作ったばかりのノードでの最初の 1 回は数秒かかることがあります）。

| 特徴 | 仕組み |
|---|---|
| 隔離 | セッションごとに gVisor のサンドボックス（Agent Substrate のアクター）で動作します |
| 集約率（密度） | 待機中のセッションは Cloud Storage にスナップショットとして退避し、ワーカーを消費しません |
| 認証情報 | サンドボックス内に認証情報はありません。エグレスゲートウェイがアクター JWT を付与し、モデルゲートウェイのみが Agent Platform を呼び出します |
| 組織の標準 | すべてのセッションが同じテンプレート（AGENTS.md、権限の deny ルール）から起動します |

構成の詳細は [docs/architecture.md](docs/architecture.md) を参照してください。

## 前提条件

- 課金が有効な Google Cloud プロジェクト（オーナー権限）
- ローカル PC または VM（Cloud Shell は不可。Agent Substrate のインストールに 5 GB 以上のディスクが必要です）
- `gcloud`（`gke-gcloud-auth-plugin` を含む）、`kubectl`、Go 1.27 以上、`git`、`make`、`curl`、`python3`
- Model Garden で有効化済みの Claude（`claude-sonnet-5-5`、`global` エンドポイント経由で呼び出し）
- 東京リージョン（`asia-northeast1`）の割り当て（クォータ）: N2D vCPU 16 以上、SSD 永続ディスク（`SSD_TOTAL_GB`）900 GB 以上
  （デフォルトの 4 × n2d-standard-4 の場合。ノードのブートディスク 4 × 100 GB と、Agent Substrate の PostgreSQL 用の 500 GB）
- 組織のポリシーでデフォルトのサービスアカウントへのロールの自動付与を無効にしている場合は、Compute Engine の
  デフォルトのサービスアカウントに、GKE のノードと Cloud Build の実行に必要なロールを付与してください

Antigravity CLI を使う場合は、`config.env` で `AGY_ACCEPT_TERMS=yes` にします。この設定にすると、初回起動時の利用規約の
確認画面を省略します。そのため、イメージをビルドする人が [Antigravity CLI の利用規約](https://antigravity.google/terms)
に同意したものとみなされます。利用データの共有はオフのままです。デフォルト（`no`）のままの場合は、Claude Code のみ利用できます。

## 使い方

```bash
cp config.env.example config.env   # PROJECT_ID を設定する
make up                            # 15〜30 分ほど: API、バケット、GKE、Agent Substrate、イメージ、デプロイ
make ui                            # http://localhost:8080 で Web コンソールを開く（ポートフォワード。8080 が使用中なら別のポートを表示）
make down                          # すべて削除する
```

`make up` は次の順に実行します。個別にも実行できます。

| ターゲット | 内容 |
|---|---|
| `make preflight` | ツール、設定、Claude の有効化を確認 |
| `make gcp` | API の有効化、スナップショット用バケット、Artifact Registry、サービスアカウント、IAM の作成と設定 |
| `make cluster` | GKE Standard クラスタ（Dataplane V2、Workload Identity）を構築（kubeconfig は `.kube/` に生成し、`~/.kube/config` は変更しない） |
| `make substrate` | Agent Substrate v1.0.0（gVisor）をインストール |
| `make images` | Cloud Build でハーネス、factory、モデルゲートウェイ（`model-gateway`）のイメージをビルド |
| `make deploy` | モデルゲートウェイ、factory、ワーカープール、アクターテンプレート、アクセスポリシーをデプロイ |

## Web コンソール

- **セッション**: エージェントハーネスを選んで「作成」をクリックし、ターミナルで指示を入力します。新しいセッションは
  開くとすぐに起動し、起動にかかった時間が表示されます。画面出力もキー入力もない状態が一定時間（デフォルト 30 秒）
  続くと自動で一時停止し、ターミナルには一時停止直前の画面と「一時停止中（0 vCPU）」が表示されます。キーを押すと
  再開し、再開にかかった時間が表示されます。
- **フロア**: 実行中と一時停止中のセッションの画面を一覧表示します（最大 12 個。一時停止中のセッションは保存済みの画面を
  表示し、問い合わせて起こすことはしません）。「まとめて依頼」を押すと、Claude Code のセッションを 10 個作り、
  サンプルリポジトリへの別々の作業（テストの追加と pytest の実行を含む）を 1 つずつ入力します。Claude Code は自動モードで
  動き、管理者設定の deny ルールはそのまま適用されます。Antigravity CLI は対話的に使うデフォルトのモードのままにしています。
- **ワーカー**: 各ワーカーで動作中のセッション、一時停止中のセッション数、従来構成で必要になる Pod 数を一覧表示します。
  「まとめて作成」を使うと、多数のセッションが少数のワーカーを共有する様子を確認できます。
- **ガバナンス**: モデルゲートウェイを経由したすべてのモデル呼び出しの履歴（セッション ID、使用モデル、ルーティング、
  ブロックの有無）を確認できます。Claude Code は起動時に、最大 1 トークンの短いリクエストを `claude-opus-5-5` と
  `claude-haiku-4-5` に 1 回ずつ送ります。許可リストにない `claude-haiku-4-5` は、モデルゲートウェイが既定のモデル
  （`claude-sonnet-5-5`）に振り替えるため、「ルーティング」として記録されます。

## 費用の目安

デフォルトの構成（東京、オンデマンド）の目安は 1 時間あたり約 1.03 ドルです（2026-12-04 時点の Cloud Billing Catalog の価格）。

| 項目 | 1 時間あたり | 単価 |
|---|---|---|
| ノード（n2d-standard-4 × 4） | 約 0.87 ドル | n2d-standard-4 1 台あたり 1 時間 0.2168 ドル |
| ディスク（バランス永続ディスク 900 GiB: ブートディスク 4 × 100 GiB、Agent Substrate の PostgreSQL 用 500 GiB） | 約 0.16 ドル | GiB 月あたり 0.13 ドル |

4 vCPU / 16 GiB のマシンの東京での料金（1 時間あたり）は、N2D 0.2168 ドル、C4A（Arm、Axion）0.2306 ドルで、
N2D のほうが安価です。スナップショットにはノードの CPU の機能が記録されるため、N2D は `--min-cpu-platform "AMD Milan"`
で CPU をそろえています。`MACHINE_TYPE` と `NODE_COUNT` は `config.env` で変えられます。

このほかに GKE のクラスタ管理手数料（1 クラスタ 1 時間あたり 0.10 ドル。ゾーンクラスタ 1 つ分は無料枠の対象）、
Cloud Storage、Artifact Registry、Cloud Build、各モデルの利用料がかかります。使い終わったら `make down` でリソースを
削除してください（PostgreSQL 用のディスクも削除します）。

## セキュリティ上の考慮事項

- サンドボックス内のハーネスが保持しているのは、プレースホルダーの認証ヘッダーのみです。一時停止時のスナップショットにも
  認証情報は残りません（`make e2e` で、スナップショットに認証情報が含まれないことを検証します）。
- 下り（外向き）通信はデフォルトで拒否されます。各セッションからの通信先は、モデルゲートウェイ（ポート 80）のみに限定されています。
- スナップショットにはコードや会話履歴が含まれます。バケットは非公開（公開アクセス防止）で、均一なバケットレベルのアクセスを
  設定しており、セッションのスナップショットは 30 日で自動削除されます（テンプレートのベースとなるゴールデンスナップショットは
  残ります）。必要に応じて CMEK（顧客管理の暗号鍵）の利用も検討してください。
- Web コンソールに公開エンドポイントはなく、`make ui` のポートフォワード経由でのみアクセスできます。クラスタ内からの受信は
  NetworkPolicy ですべて拒否し、`localhost` 以外の宛先名のリクエストと、ほかのサイトのページからの書き込みも拒否します。
  認証機能は備えていないため、ポートフォワードしたポートを共有ネットワークなどに公開しないでください。
- 本リポジトリはデモ用途であり、本番環境での利用は想定していません。

## 制限事項

- 一時停止は、画面の出力もキー入力もない状態が一定時間続いたときに実行されます。通常はユーザーの入力待ちのときですが、
  出力のないまま長く続く処理も対象になります（再開すると、処理は続きから動きます）。
- クラスタを作った直後は、ノードごとの最初の起動や復元に数秒かかることがあります（新しいクラスタでの計測では約 7.5 秒。2 回目以降は約 0.3 秒）。
- 一時停止すると、確立済みのネットワーク接続は切断されます。Claude Code では、切れたモデル呼び出しが自動で再試行されることを
  確認しています（Antigravity CLI では未確認）。
- Claude は `global` エンドポイントで呼び出すため、データの処理・保存リージョン（データレジデンシー）は指定できません。
- Agent Substrate は E2 マシンタイプと GPU のパススルーに対応していません。
- Antigravity CLI は Gemini API モードで動作させ、モデルゲートウェイ経由で Agent Platform に中継します
  （ADC［アプリケーションのデフォルト認証情報］モードは、サンドボックス内に Google Cloud の認証トークンが必要になるため使用しません）。

## テスト

```bash
make test       # Go と Web のオフラインテスト
make e2e        # デプロイ済み環境での E2E テスト（Claude Code と Antigravity CLI の両方）
make floor      # 「まとめて依頼」: 10 個の Claude Code が同時に別々の作業をする様子の測定
make capacity   # 100 セッションでの集約率（密度）と、同時に再開したときの所要時間の測定
```

測定結果は [docs/measurements.md](docs/measurements.md) にあります。

## ライセンス

Apache License 2.0

This is not an officially supported Google product.
