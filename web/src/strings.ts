// Every visible string of the console (terminology per the design doc §6.4).
export const S = {
  appTitle: 'Software Factory on GKE',
  appSubtitle: 'コーディングエージェントを Agent Substrate で動かす',
  tabs: { sessions: 'セッション', floor: 'フロア', workers: 'ワーカー', governance: 'ガバナンス' },
  floorTitle: 'フロア',
  floorRun: 'まとめて依頼（10 件）',
  floorRunning: '依頼を実行中…',
  floorRunningPill: '実行中',
  floorSuspended: '一時停止中（0 vCPU）',
  floorEmpty: '実行中のセッションはありません。「まとめて依頼」で、10 個のエージェントにそれぞれ作業を渡せます。',
  create: 'セッションを作成',
  harness: 'エージェントハーネス',
  repo: 'リポジトリ',
  createButton: '作成',
  creating: '作成しています…',
  sessionsTitle: 'セッション',
  noSessions: 'セッションはまだありません。左上から作成してください。',
  pickSession: 'セッションを選ぶと、ここにターミナルが表示されます。',
  suspend: '一時停止',
  delete: '削除',
  worker: 'ワーカー',
  overlaySuspended: '一時停止中（0 vCPU）— キーを押すと再開します',
  overlayWaiting: 'ワーカーの空き待ち…',
  connectionLost: '接続が切れました。ページを再読み込みしてください',
  sessionsCount: 'セッション数',
  running: '実行中',
  suspendedCount: '一時停止中（0 vCPU）',
  idleWorkers: '待機中ワーカー',
  podPerAgent: '従来構成の必要 Pod 数',
  podPerAgentHint: '1 エージェント = 1 Pod 換算',
  workersTitle: 'ワーカープール',
  workerIdle: '待機中',
  snapshotsTitle: '一時停止中のセッション（0 vCPU、状態はスナップショットに保存）',
  bulkTitle: 'セッションをまとめて作成',
  bulkButton: 'まとめて作成',
  bulkStarted: (n: number) => `${n} 個のセッションの作成を開始しました（1 つずつ作成し、ハーネスが起動したら一時停止します）`,
  calls: 'モデル呼び出し',
  routing: 'ルーティング',
  blocked: 'ブロック数',
  latency: 'レイテンシ',
  colTime: '時刻',
  colSession: 'セッション',
  colKind: '種類',
  colModel: 'モデル',
  colStatus: 'ステータス',
  governanceNote:
    'エージェントは鍵を持っていません。プレースホルダーの認証ヘッダーを Agent Substrate のエグレスゲートウェイがアクター JWT に置き換え、モデルゲートウェイが検証してから Agent Platform を呼び出します。',
  noCalls: 'まだモデル呼び出しはありません。',
}

export const resumeLabel = (ms: number) => `前回の再開: ${ms} ms`
export const resumeTime = (ms: number) => `再開時間: ${ms} ms`
export const startTime = (ms: number) => `起動時間: ${ms} ms`
export const idleSetting = (seconds: number) => `自動一時停止: ${seconds} 秒`

export function stateLabel(state: string): string {
  switch (state) {
    case 'running':
      return '実行中'
    case 'suspended':
      return '一時停止中（0 vCPU）'
    case 'resuming':
      return '再開中'
    case 'suspending':
      return '一時停止しています'
    case 'crashed':
      return 'エラー'
    default:
      return '不明'
  }
}
