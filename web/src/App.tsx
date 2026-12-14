import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Navigate, NavLink, Route, Routes, useLocation, useNavigate } from 'react-router-dom';
import { api, AuthStatus, Drive, formatBytes, setCsrfToken, Transfer } from './api';
import { SetupWizard } from './components/SetupWizard';
import { FileBrowser } from './components/FileBrowser';
import { BackupPanel } from './components/BackupPanel';
import { S3Panel } from './components/S3Panel';
import { EnvSettingsPanel } from './components/EnvSettingsPanel';
import { AgentChatPanel } from './components/AgentChatPanel';

interface Toast {
  id: number;
  kind: 'ok' | 'err';
  text: string;
}

export const App: React.FC = () => {
  const [status, setStatus] = useState<AuthStatus | null>(null);
  const [drives, setDrives] = useState<Drive[]>([]);
  const [activeDriveId, setActiveDriveId] = useState('');
  const [setupDone, setSetupDone] = useState(false);
  const [manualToken, setManualToken] = useState('');
  const [disconnectInfo, setDisconnectInfo] = useState<{ err?: string; manualSteps?: string } | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const [transfers, setTransfers] = useState<Transfer[]>([]);
  const [trayOpen, setTrayOpen] = useState(false);
  const [trayDismissed, setTrayDismissed] = useState(false);
  const uploadTriggerRef = useRef<(() => void) | null>(null);
  const navigate = useNavigate();
  const location = useLocation();

  const notify = useCallback((kind: 'ok' | 'err', text: string) => {
    const id = Date.now() + Math.random();
    setToasts((prev) => [...prev, { id, kind, text }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id));
    }, 4200);
  }, []);

  const refresh = useCallback(async () => {
    try {
      const st = await api.authStatus();
      if (st.csrfToken) setCsrfToken(st.csrfToken);
      if (st.authenticated && st.telegram.stage === 'ready') {
        const dl = await api.listDrives();
        const list = dl.drives || [];
        setDrives(list);
        if (list.length > 0 && !activeDriveId) {
          setActiveDriveId(list[0].id);
        }
      }
      setStatus(st);
    } catch (e) {
      notify('err', e instanceof Error ? e.message : String(e));
    }
  }, [activeDriveId, notify]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  useEffect(() => {
    if (!status?.authenticated) return;
    const es = new EventSource('/api/transfers/events');
    es.addEventListener('snapshot', (ev) => {
      try {
        const list: Transfer[] = JSON.parse((ev as MessageEvent).data);
        setTransfers(list);
        if (!list.some((t) => t.status === 'running')) {
          setTrayDismissed(true);
        }
      } catch {}
    });
    es.addEventListener('transfer', (ev) => {
      try {
        const item: Transfer = JSON.parse((ev as MessageEvent).data);
        setTransfers((prev) => [item, ...prev.filter((t) => t.id !== item.id)].slice(0, 15));
        if (item.status === 'running') {
          setTrayDismissed(false);
          setTrayOpen(true);
        }
      } catch {}
    });
    return () => es.close();
  }, [status?.authenticated]);

  const handleBootstrap = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const st = await api.bootstrap(manualToken.trim());
      setManualToken('');
      setStatus(st);
      if (st.csrfToken) setCsrfToken(st.csrfToken);
      await refresh();
    } catch (ex) {
      notify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const handleDisconnect = async () => {
    if (!window.confirm('Disconnect Telegram session and wipe local credentials/keyring entries?')) return;
    setDisconnectInfo(null);
    try {
      const res = await api.disconnect();
      if (res.revocationErr) {
        setDisconnectInfo({ err: res.revocationErr, manualSteps: res.manualSteps });
      } else {
        notify('ok', 'Disconnected Telegram session and cleared local credentials');
      }
      setSetupDone(false);
      setDrives([]);
      setActiveDriveId('');
      navigate('/setup', { replace: true });
      await refresh();
    } catch (ex) {
      notify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const activeTransfersCount = transfers.filter((t) => t.status === 'running').length;

  useEffect(() => {
    if (activeTransfersCount === 0 && transfers.length > 0 && !transfers.some((t) => t.status === 'failed')) {
      const id = setTimeout(() => {
        setTrayDismissed(true);
        setTrayOpen(false);
      }, 3500);
      return () => clearTimeout(id);
    }
  }, [activeTransfersCount, transfers]);

  if (!status) {
    return (
      <div className="center-shell" style={{ textAlign: 'center' }}>
        <p className="muted">Loading TeleDrive...</p>
      </div>
    );
  }

  if (!status.authenticated) {
    return (
      <div className="center-shell">
        <div className="card col">
          <div className="brand-title">
            <div className="brand-logo">TD</div>
            TeleDrive Local Access
          </div>
          <p className="muted" style={{ margin: 0 }}>
            Open the bootstrap URL printed in your terminal, or paste your local authorization token below.
          </p>
          <form className="row" onSubmit={(e) => void handleBootstrap(e)}>
            <input
              type="password"
              placeholder="Local bootstrap token"
              value={manualToken}
              onChange={(e) => setManualToken(e.target.value)}
              style={{ flex: 1 }}
              required
            />
            <button type="submit">Authorize Browser</button>
          </form>
        </div>
      </div>
    );
  }

  const needsSetup = status.telegram.stage !== 'ready' || (!setupDone && drives.length === 0);
  const activeDrive = drives.find((d) => d.id === activeDriveId) || drives[0] || null;

  if (needsSetup) {
    return (
      <>
        <Routes>
          <Route
            path="/setup"
            element={
              <SetupWizard
                status={status}
                onRefresh={refresh}
                onComplete={() => {
                  setSetupDone(true);
                  void refresh();
                  navigate('/files', { replace: true });
                }}
              />
            }
          />
          <Route path="*" element={<Navigate to="/setup" replace />} />
        </Routes>
        <div className="toast-stack">
          {toasts.map((t) => (
            <div key={t.id} className={`toast ${t.kind}`}>{t.text}</div>
          ))}
        </div>
      </>
    );
  }

  const pageTitle = location.pathname.startsWith('/trash')
    ? 'Trash'
    : location.pathname.startsWith('/backups')
    ? 'Auto-Backup Folders'
    : location.pathname.startsWith('/s3')
    ? 'S3-Compatible Gateway'
    : location.pathname.startsWith('/assistant')
    ? 'Local AI Assistant'
    : location.pathname.startsWith('/settings')
    ? 'Settings'
    : 'My Files';

  return (
    <div className="layout">
      <aside className="sidebar">
        <div className="brand-row">
          <div className="brand-title">
            <div className="brand-logo">TD</div>
            TeleDrive
          </div>
          <span className="badge ok">Online</span>
        </div>

        <button
          className="upload-cta"
          onClick={() => {
            if (!location.pathname.startsWith('/files')) {
              navigate('/files');
              setTimeout(() => uploadTriggerRef.current?.(), 50);
            } else {
              uploadTriggerRef.current?.();
            }
          }}
        >
          ⬆️ Upload Files
        </button>

        {drives.length > 0 && (
          <select
            value={activeDrive?.id || ''}
            onChange={(e) => setActiveDriveId(e.target.value)}
            style={{ width: '100%' }}
          >
            {drives.map((d) => (
              <option key={d.id} value={d.id}>
                {d.encrypted ? '🔒 ' : '☁️ '}
                {d.name}
              </option>
            ))}
          </select>
        )}

        <nav className="nav-list">
          <NavLink to="/files" className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`}>
            📁 My Files
          </NavLink>
          <NavLink to="/trash" className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`}>
            🗑️ Trash
          </NavLink>
          <NavLink to="/backups" className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`}>
            🔄 Auto-Backup
          </NavLink>
          <NavLink to="/s3" className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`}>
            🪣 S3 Gateway
          </NavLink>
          <NavLink to="/assistant" className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`}>
            🤖 AI Assistant
          </NavLink>
          <NavLink to="/settings" className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`}>
            ⚙️ Settings
          </NavLink>
        </nav>

        <div className="sidebar-footer">
          {activeDrive && (
            <>
              <span className="badge accent">
                {activeDrive.encrypted ? '🔒 age Encrypted' : 'Standard Drive'}
              </span>
              <span className="muted" style={{ fontSize: '0.78rem' }}>
                Limit: {formatBytes(activeDrive.maxFileSize)} / msg
              </span>
            </>
          )}
        </div>
      </aside>

      <div className="main-area">
        <header className="main-header">
          <h2 style={{ margin: 0, fontSize: '1.15rem' }}>{pageTitle}</h2>
          <div className="row">
            <span className="muted">Tip: Drag &amp; drop files anywhere in My Files to upload</span>
          </div>
        </header>

        <main className="main-content">
          {disconnectInfo && (
            <div className="warning">
              <strong>Session revocation reported an error:</strong> {disconnectInfo.err}
              <br />
              {disconnectInfo.manualSteps}
            </div>
          )}

          <Routes>
            <Route
              path="/files/*"
              element={
                <FileBrowser
                  activeDrive={activeDrive}
                  showTrash={false}
                  uploadTriggerRef={uploadTriggerRef}
                  onNotify={notify}
                  onRefreshDrives={refresh}
                />
              }
            />
            <Route
              path="/trash"
              element={
                <FileBrowser
                  activeDrive={activeDrive}
                  showTrash={true}
                  uploadTriggerRef={uploadTriggerRef}
                  onNotify={notify}
                  onRefreshDrives={refresh}
                />
              }
            />
            <Route path="/backups" element={<BackupPanel />} />
            <Route path="/s3" element={<S3Panel />} />
            <Route
              path="/assistant"
              element={<AgentChatPanel activeDrive={activeDrive} onNotify={notify} />}
            />
            <Route
              path="/settings"
              element={
                <div className="col" style={{ gap: 16 }}>
                  <EnvSettingsPanel onNotify={notify} />
                  <div className="card col">
                    <h2>Service &amp; Session Settings</h2>
                    <div className="notice">{status.sessionNotice}</div>
                    <p className="muted" style={{ margin: 0 }}>
                      <strong>Stopping TeleDrive ({status.os}):</strong> {status.stopGuide}
                    </p>
                    <p className="muted" style={{ margin: 0 }}>
                      Closing this browser tab keeps active backups and the S3 gateway running in the background.
                    </p>
                    <div>
                      <button className="danger" onClick={() => void handleDisconnect()}>
                        Disconnect Telegram &amp; Wipe Local Credentials
                      </button>
                    </div>
                  </div>
                </div>
              }
            />
            <Route path="*" element={<Navigate to="/files" replace />} />
          </Routes>
        </main>
      </div>

      {transfers.length > 0 && !trayDismissed && (
        <div className="transfers-tray">
          <div className="transfers-header" onClick={() => setTrayOpen(!trayOpen)}>
            <span>
              {activeTransfersCount > 0
                ? `Uploading / Downloading (${activeTransfersCount} active)`
                : `Recent Transfers (${transfers.length})`}
            </span>
            <div className="row" style={{ gap: 6 }}>
              <span>{trayOpen ? '▾' : '▴'}</span>
              <button
                className="ghost"
                style={{ padding: '0 4px', fontSize: '0.85rem' }}
                title="Dismiss"
                onClick={(e) => {
                  e.stopPropagation();
                  setTrayDismissed(true);
                  setTrayOpen(false);
                }}
              >
                ✕
              </button>
            </div>
          </div>
          {trayOpen && (
            <div className="transfers-body">
              {transfers.slice(0, 8).map((t) => {
                const pct =
                  t.bytesTotal > 0
                    ? Math.min(100, Math.round((t.bytesDone / t.bytesTotal) * 100))
                    : t.status === 'completed'
                    ? 100
                    : 0;
                return (
                  <div key={t.id} className="transfer-row">
                    <div className="row" style={{ justifyContent: 'space-between', flexWrap: 'nowrap' }}>
                      <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        {t.kind === 'upload' ? '⬆️ ' : '⬇️ '}
                        {t.filePath}
                      </span>
                      <span className="muted">{t.status === 'completed' ? '✓' : t.status === 'failed' ? '✕' : `${pct}%`}</span>
                    </div>
                    <div className="progress-bar">
                      <div
                        className={`progress-fill ${t.status === 'completed' ? 'ok' : t.status === 'failed' ? 'err' : ''}`}
                        style={{ width: `${pct}%` }}
                      />
                    </div>
                    {t.error && <span style={{ color: '#fca5a5', fontSize: '0.76rem' }}>{t.error}</span>}
                  </div>
                );
              })}
            </div>
          )}
        </div>
      )}

      <div className="toast-stack">
        {toasts.map((t) => (
          <div key={t.id} className={`toast ${t.kind}`}>
            {t.kind === 'ok' ? '✓ ' : '⚠️ '}
            {t.text}
          </div>
        ))}
      </div>
    </div>
  );
};
