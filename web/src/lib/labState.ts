import type { LabState } from '../types'

export const labStateWords: Record<LabState, string> = {
  pending_approval: 'Waiting for approval', provisioning: 'Starting', ready: 'Running', destroying: 'Ending', destroyed: 'Ended',
  failed: 'Failed to start', rejected: 'Rejected', expired: 'Request expired', asleep: 'Asleep', waking: 'Waking',
}

export const labStateBadge = (s: LabState): string =>
  s === 'ready' ? 'in_progress' : s === 'failed' ? 'failing' : s === 'pending_approval' ? 'warn' : ''
