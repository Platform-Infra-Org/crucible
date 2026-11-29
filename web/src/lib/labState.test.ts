import { expect, test } from 'vitest'
import { labStateBadge, labStateWords } from './labState'
import type { LabState } from '../types'

const all: LabState[] = ['pending_approval', 'provisioning', 'ready', 'destroying', 'destroyed', 'failed', 'rejected', 'expired', 'asleep', 'waking']

test('every state has plain words', () => {
  for (const s of all) expect(labStateWords[s]).toBeTruthy()
  expect(labStateWords.ready).toBe('Running')
  expect(labStateWords.pending_approval).toBe('Waiting for approval')
  expect(labStateWords.failed).toBe('Failed to start')
})

test('badge classes', () => {
  expect(labStateBadge('ready')).toBe('in_progress')
  expect(labStateBadge('failed')).toBe('failing')
  expect(labStateBadge('pending_approval')).toBe('warn')
  expect(labStateBadge('destroyed')).toBe('')
})
