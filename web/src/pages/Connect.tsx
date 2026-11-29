import { useState } from 'react'
import { api } from '../api'
import { useFetch } from '../useFetch'
import { toast } from '../lib/alerts'

export function ConnectPage() {
  const [cmd, setCmd] = useState<{ token: string; command: string }>()
  const [err, setErr] = useState<string>()
  const [revoked, setRevoked] = useState(false)
  const { data: status } = useFetch<{ online: boolean; contexts?: { name: string; server: string }[] }>('/api/agent/status', 3000)
  return (
    <section className="page">
      <h1>Connect your laptop</h1>
      <p className={status?.online ? 'pass' : 'muted'} role="status">
        {status?.online ? '● Agent connected. Your forge is lit.' : '○ No agent connected yet.'}
      </p>
      <p>
        Laptop and cluster labs run through the <code>crucible agent</code> on your own machine. You need Docker with the compose plugin (macOS, Linux, or Windows with WSL2).
      </p>
      <ol>
        <li>Get the <code>crucible</code> program for your platform from your admin.</li>
        <li>
          Generate a pairing token. A new token replaces the previous one; one agent runs per account.
          <p><button className={status?.online ? 'ghost' : 'primary'} onClick={async () => {
            if (status?.online && !window.confirm('Your agent is connected now. A new token disconnects it until you run the new command. Generate one anyway?')) return
            setErr(undefined)
            try {
              setCmd(await api('/api/agent/tokens', { method: 'POST' }))
            } catch (e) {
              setErr((e as Error).message)
            }
          }}>Generate pairing token</button></p>
        </li>
        <li>
          Run this command and leave it running while you do labs.
          {cmd ? (
            <>
              <pre className="command">{cmd.command}</pre>
              <p className="muted">
                Token (shown once): <code data-testid="pairing-token">{cmd.token}</code>
              </p>
              <button className="ghost" onClick={() => navigator.clipboard.writeText(cmd.command).then(() => toast('Command copied.'), () => toast('Could not copy: select the command and copy it by hand.'))}>Copy command</button>
            </>
          ) : <p className="muted">The command appears here once you generate a token.</p>}
        </li>
      </ol>
      {err && <p className="error" role="alert">{err}</p>}
      <details className="lab-settings">
        <summary>Cluster labs</summary>
        <p className="muted">
          Cluster labs run on a cluster from your kubeconfig. {status?.contexts?.length
            ? <>Your agent sees: {status.contexts.map((c) => c.name).join(', ')}.</>
            : <>No cluster? Run <code>crucible agent cluster up</code> to make one on this laptop (needs Docker), or point the agent at your kubeconfig with <code>--kubeconfig</code>.</>}
        </p>
      </details>
      <p className="muted">
        Lost a laptop, or done with labs?{' '}
        <button className="ghost small" onClick={async () => {
          if (!window.confirm('Revoke pairing? Your laptop agent is disconnected and its token stops working.')) return
          setErr(undefined)
          try {
            await api('/api/agent/tokens', { method: 'DELETE' })
            setCmd(undefined)
            setRevoked(true)
          } catch (e) {
            setErr((e as Error).message)
          }
        }}>Revoke pairing</button>
      </p>
      {revoked && <p className="muted" role="status">Pairing revoked. Your laptop agent is disconnected.</p>}
    </section>
  )
}
