import { Fragment, type ReactNode } from 'react'
import { useLocation } from 'react-router'

// Remounts its page on every path change, so moving between two items of one route (reading to
// reading, quiz to quiz) starts with fresh state instead of the last item's busy flag and result.
export function PerPath({ children }: { children: ReactNode }) {
  return <Fragment key={useLocation().pathname}>{children}</Fragment>
}
