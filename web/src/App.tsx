import { AccountGate } from './Account'
import { ChatDraftProvider } from './ChatDrafts'
import { TaskWorkspace } from './task/TaskWorkspace'
import './styles.css'
import './chat.css'
export default function App() {
  return <AccountGate><ChatDraftProvider><TaskWorkspace /></ChatDraftProvider></AccountGate>
}
