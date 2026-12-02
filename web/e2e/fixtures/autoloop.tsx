import { createRoot } from 'react-dom/client'
import { LoopsHome } from '../../src/components/autoloop/LoopsHome'
import '../../src/index.css'
import '../../src/fonts'

createRoot(document.getElementById('root')!).render(
  <div className="flex h-dvh min-h-0 flex-col bg-background text-foreground">
    <LoopsHome sessions={[]} onOpenSession={() => {}} />
  </div>,
)
