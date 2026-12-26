import { useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import AgentHeaderSettings from './AgentHeaderSettings';
import PasskeySettings from './PasskeySettings';
import TurnstileSettingsForm from './TurnstileSettingsForm';

export default function SecuritySettings() {
  const session = useOutletContext<Session>();
  return (
    <div className="min-w-0 space-y-6">
      <PasskeySettings />
      {session.user.role === 'admin' && <TurnstileSettingsForm session={session} />}
      {session.user.role === 'admin' && <AgentHeaderSettings session={session} />}
    </div>
  );
}
