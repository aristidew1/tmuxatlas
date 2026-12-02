import { useState } from 'react'
import { ArrowLeft } from 'lucide-react'
import type { Session } from '../../hooks/useSessions'
import { Button } from '../ui'
import { LoopsPage } from '../loops/LoopsPage'
import { AutoLoopsPage } from './AutoLoopsPage'

interface LoopsHomeProps {
  currentUsername?: string | null
  sessions: Session[]
  onOpenSession: (key: string) => void
  onRefreshSessions?: () => Promise<void> | void
}

/** The Loops page: autonomous loops, with the previous loops one click away. */
export function LoopsHome(props: LoopsHomeProps) {
  const [legacy, setLegacy] = useState(false)
  if (!legacy) return <AutoLoopsPage onOpenLegacy={() => setLegacy(true)} />
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="shrink-0 border-b border-border/70 px-4 py-2 sm:px-6">
        <Button size="sm" variant="ghost" leadingIcon={<ArrowLeft size={14} />} onClick={() => setLegacy(false)}>
          Revenir aux boucles autonomes
        </Button>
      </div>
      <LoopsPage {...props} />
    </div>
  )
}
