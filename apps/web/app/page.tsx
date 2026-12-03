import ChatPanel from '../components/ChatPanel';
import ByokSettings from '../components/ByokSettings';

export default function Home() {
  return (
    <main>
      <h1>EntityFlow</h1>
      <p>
        AI-powered CRM with entity resolution at its core. Bring your own key — your LLM credentials
        never touch our servers.
      </p>
      <p>Placeholder page — features land issue by issue from the TDD backlog.</p>
      <ByokSettings />
      <ChatPanel />
    </main>
  );
}
