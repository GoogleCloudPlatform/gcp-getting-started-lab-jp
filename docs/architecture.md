# アーキテクチャ

```mermaid
flowchart LR
  subgraph user["利用者"]
    browser["ブラウザ<br/>（make ui のポートフォワード）"]
  end
  subgraph gke["GKE Standard（Dataplane V2、Workload Identity）"]
    subgraph sys["ns: sf-system"]
      factory["factory<br/>コンソール + API + 一時停止の判定"]
      gateway["model-gateway<br/>JWT 検証・モデルの方針・呼び出し記録"]
    end
    subgraph ate["ns: ate-system（Agent Substrate v1.0.0）"]
      api["ate-api-server"]
      router["atenet-router<br/>（mTLS、ate-target-actor）"]
      egress["atenet-egress<br/>（既定拒否、アクター JWT の付与）"]
      idp["idp（JWKS）"]
    end
    subgraph workers["ns: sf-workers（WorkerPool sf-harness）"]
      subgraph w1["ワーカー（gVisor）"]
        actor["アクター = 1 セッション<br/>ptyd + tmux + Claude Code / Antigravity CLI<br/>/workspace/todo-api"]
      end
    end
  end
  gcs[("Cloud Storage<br/>スナップショット")]
  ap["Agent Platform<br/>global エンドポイント<br/>Claude / Gemini"]

  browser -- "WebSocket /api/sessions/{id}/tty" --> factory
  factory -- "gRPC（SA トークン）" --> api
  factory -- "WebSocket（Pod 証明書）" --> router --> actor
  actor -- "プレースホルダーのヘッダー" --> egress -- "アクター JWT" --> gateway
  gateway -- "JWKS" --> idp
  gateway -- "Workload Identity" --> ap
  api -. "一時停止 / 再開" .-> gcs
```

## コンポーネント

| コンポーネント | 役割 | 実装 |
|---|---|---|
| factory | Web コンソール、セッションの作成と削除、ブラウザのターミナルとアクターの中継、一時停止の判定 | `cmd/factory`、`internal/factory`、`web/` |
| model-gateway | アクター JWT の検証、モデルの許可リストとルーティング、Agent Platform の呼び出し、呼び出しの記録 | `cmd/model-gateway`、`internal/gateway` |
| ptyd | アクターの中でハーネスを tmux で起動し、`/tty`（WebSocket）、`/screen`、`/status` を提供 | `cmd/ptyd`、`internal/ptyd` |
| ハーネスイメージ | Claude Code、Antigravity CLI、組織の標準（AGENTS.md、権限の deny ルール、初回起動の設定）、サンプルリポジトリ | `harness/` |
| Agent Substrate | アクターのスケジュール、スナップショットの保存と復元、ルーター、エグレス | [agent-substrate/substrate](https://github.com/agent-substrate/substrate) v1.0.0 |

## 信頼の境界

- **サンドボックス（アクター）の中**: ハーネス、ptyd、作業中のリポジトリ。認証情報は持たず、外に出られるのは
  モデルゲートウェイのポート 80 だけ（EgressPolicy、DNS もこのホスト名しか解決しない）。
- **アクターに到達できるのは factory だけ**: atenet-router は `--ingress-allowed-spiffe-ids` に factory の SPIFFE ID だけを許可。
- **Agent Platform を呼べるのは model-gateway だけ**: `roles/aiplatform.user` は model-gateway の
  Kubernetes サービスアカウント（Workload Identity）にだけ付与。
- **呼び出し記録（ポート 9090）を読めるのは factory だけ**: NetworkPolicy で制限。
- **Web コンソール（factory）に入れるのはポートフォワードだけ**: NetworkPolicy で受信をすべて拒否し、`localhost` 以外の
  Host ヘッダーと、ほかのサイトの Origin からの書き込みを拒否。

## 主な流れ

### セッションの作成

```mermaid
sequenceDiagram
  participant B as ブラウザ
  participant F as factory
  participant A as ate-api-server
  participant R as atenet-router
  participant P as ptyd（アクター内）
  B->>F: POST /api/sessions {harness}
  F->>A: CreateActor（テンプレート = ゴールデンスナップショット）
  F->>A: CreateActorEgressPolicy（モデルゲートウェイだけ、JWT 付与）
  F-->>B: {id}
  B->>F: WebSocket /api/sessions/{id}/tty
  F->>R: WebSocket /tty（ate-target-actor: atespace/id）
  R->>R: 空きワーカーを確保してゴールデンスナップショットを復元
  R->>P: 転送
  P->>P: 初回接続でハーネスを tmux で起動
  F-->>B: {"type":"started","ms":N}
```

一度も一時停止していないセッション（Agent Substrate の `lastAssignedGeneration` が 1 以下。新しいアクターは、テンプレートのゴールデンスナップショットを世代 1 として持ち、一時停止のたびに 1 増えます）は、ターミナルを開いた時点で起動します。
一時停止したことのあるセッションは、キー入力で再開します。ほかのタブで再開した場合は、残りのタブも自動で接続し直します。

### 一時停止（アイドル）

```mermaid
sequenceDiagram
  participant F as factory
  participant A as ate-api-server
  participant R as atenet-router
  participant P as ptyd
  loop 2 秒ごと（実行中のセッションだけ）
    F->>R: GET /status
    R->>P: 転送
    P-->>F: 画面が変わっていない秒数、入力のない秒数
  end
  F->>R: GET /screen（最後の画面を保存）
  F->>F: ブラウザ側の接続は残し、アクターへの接続だけ閉じる
  F->>A: SuspendActor（スナップショットをノードに保存。約 5 分後に Cloud Storage へ）
  F->>F: 成功したらブラウザに「一時停止中」を通知（失敗したら接続し直す）
```

### 再開（キー入力）

```mermaid
sequenceDiagram
  participant B as ブラウザ
  participant F as factory
  participant R as atenet-router
  participant P as ptyd
  B->>F: キー入力
  F->>R: WebSocket /tty
  R->>R: 空きワーカーを確保してスナップショットを復元（全ワーカーが使用中なら待機）
  R->>P: 転送（同じプロセス、同じ画面）
  F-->>B: {"type":"resumed","ms":N}
  F->>P: キー入力を転送
```

### まとめて依頼（フロア）

`POST /api/floor/tasks` を受けると、factory は Claude Code のセッションを 10 個作り（同時に起動するのはワーカーの数まで）、
それぞれの画面が落ち着くのを待ってから、`internal/factory/floor-tasks.json` の作業を 1 つずつ `ptyd` の `/keys` に
送ります（Enter 付き）。実行中に再び押すと 409 を返します。進み具合は `GET /api/floor/tasks`（waiting / typed / failed）、
フロアの一覧は `GET /api/floor` で取得します。一覧は実行中のセッションだけ `ptyd` に画面を問い合わせ、一時停止中の
セッションは一時停止のときに保存した画面を返します（問い合わせると、それだけでアクターが再開してしまうため）。
Claude Code は自動モード（ツールの承認なし）で動き、管理者設定の deny ルールはそのまま適用されます。Antigravity CLI は
使いません（無人で動かすための自動モードは、このデモの deny ルールとの組み合わせで期待どおりに動かなかったため）。

### モデルの呼び出し

```mermaid
sequenceDiagram
  participant H as ハーネス（アクター内）
  participant E as atenet-egress
  participant G as model-gateway
  participant I as idp
  participant V as Agent Platform
  H->>E: POST（Authorization: Bearer プレースホルダー / X-Goog-Api-Key: プレースホルダー）
  E->>E: EgressPolicy を確認し、ヘッダーをアクター JWT に置き換え
  E->>G: 転送
  G->>I: JWKS（キャッシュ）
  G->>G: JWT を検証（audience、有効期限、sub = actor/atespace/id）、モデルの方針を適用
  G->>V: Workload Identity のトークンで呼び出し（global）
  V-->>H: ストリーミングの応答
```
