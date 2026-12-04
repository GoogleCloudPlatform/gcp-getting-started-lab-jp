import { stateLabel } from '../strings'

export function StatePill({ state }: { state: string }) {
  return <span className={`pill pill-${state}`}>{stateLabel(state)}</span>
}
