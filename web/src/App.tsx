import { AccountProvider } from './Account'
import { ChatDraftProvider } from './ChatDrafts'
import { TaskWorkspace } from './task/TaskWorkspace'
import './styles.css'
import './chat.css'
export default function App() {
  return <AccountProvider><ChatDraftProvider><TaskWorkspace /></ChatDraftProvider></AccountProvider>
}
