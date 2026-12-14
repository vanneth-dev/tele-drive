import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Navigate, NavLink, Route, Routes, useLocation, useNavigate } from 'react-router-dom';
import { api, AuthStatus, Drive, formatBytes, setCsrfToken, Transfer } from './api';
import { SetupWizard } from './components/SetupWizard';
import { FileBrowser } from './components/FileBrowser';
import { BackupPanel } from './components/BackupPanel';
import { S3Panel } from './components/S3Panel';
import { EnvSettingsPanel } from './components/EnvSettingsPanel';
import { AgentChatPanel } from './components/AgentChatPanel';
import {
  IconCheck,
  IconChevronDown,
  IconCloud,
  IconDatabase,
  IconDownload,
  IconFolder,
  IconLock,
  IconLogo,
  IconMenu,
  IconMoon,
  IconRefresh,
  IconSettings,
  IconShield,
  IconSparkles,
  IconSun,
  IconTrash,
  IconUpload,
  IconX,
} from './components/Icons';

interface Toast {
  id: number;
  kind: 'ok' | 'err';
  text: string;
}

type Theme = 'light' | 'dark';

function getInitialTheme(): Theme {
  try {
    const saved = localStorage.getItem('teledrive-theme');
    if (saved === 'dark' || saved === 'light') return saved;
  } catch {}
  return 'light';
}

export const App: React.FC = () => {
  const [theme, setTheme] = useState<Theme>(getInitialTheme);
  const [railOpen, setRailOpen] = useState(false);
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

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme);
    try {
      localStorage.setItem('teledrive-theme', theme);
    } catch {}
  }, [theme]);

  useEffect(() => {
    setRailOpen(false);
  }, [location.pathname]);

  const toggleTheme = () => setTheme((prev) => (prev === 'light' ? 'dark' : 'light'));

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
      <div className="auth-backdrop">
        <div className="brand-mark">
          <div className="brand-emblem">
            <IconLogo size={16} />
          </div>
          <span>Loading TeleDrive...</span>
        </div>
      </div>
    );
  }

  if (!status.authenticated) {
    return (
      <div className="auth-backdrop">
        <div className="auth-shell">
          <div className="auth-header">
            <div className="brand-mark">
              <div className="brand-emblem">
                <IconLogo size={16} />
              </div>
              <span>TeleDrive</span>
            </div>
            <button
              type="button"
              className="ghost icon-btn"
              onClick={toggleTheme}
              title={theme === 'light' ? 'Switch to dark mode' : 'Switch to light mode'}
              aria-label="Toggle color theme"
            >
              {theme === 'light' ? <IconMoon size={16} /> : <IconSun size={16} />}
            </button>
          </div>

          <div className="auth-card">
            <div>
              <h2>Authorize this browser</h2>
              <p className="panel-subtitle">
                Open the bootstrap link printed in your terminal, or paste your local authorization token below.
              </p>
            </div>
            <form className="col" onSubmit={(e) => void handleBootstrap(e)}>
              <label className="field-label">
                Local bootstrap token
                <input
                  type="password"
                  placeholder="Paste token from terminal"
                  value={manualToken}
                  onChange={(e) => setManualToken(e.target.value)}
                  required
                />
              </label>
              <div>
                <button type="submit">Authorize browser</button>
              </div>
            </form>
          </div>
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
                theme={theme}
                onToggleTheme={toggleTheme}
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
            <div key={t.id} className={`toast ${t.kind}`}>
              {t.kind === 'ok' ? <IconCheck size={15} /> : <IconX size={15} />}
              <span>{t.text}</span>
            </div>
          ))}
        </div>
      </>
    );
  }

  const isFilesRoute = location.pathname.startsWith('/files') || location.pathname.startsWith('/trash');
  const isAssistantRoute = location.pathname.startsWith('/assistant');
  const isFlushWorkspace = isFilesRoute || isAssistantRoute;

  const pageTitle = location.pathname.startsWith('/trash')
    ? 'Trash'
    : location.pathname.startsWith('/backups')
    ? 'Auto-Backup Folders'
    : location.pathname.startsWith('/s3')
    ? 'S3 Gateway'
    : location.pathname.startsWith('/assistant')
    ? 'AI Assistant'
    : location.pathname.startsWith('/settings')
    ? 'Settings'
    : 'My Files';

  return (
    <div className="app-shell">
      {railOpen && <div className="rail-backdrop" onClick={() => setRailOpen(false)} />}

      <aside className={`rail ${railOpen ? 'open' : ''}`}>
        <div className="rail-brand">
          <div className="brand-mark">
            <div className="brand-emblem">
              <IconLogo size={16} />
            </div>
            <span>TeleDrive</span>
          </div>
          <span className="badge ok">
            <span className="status-dot ok" />
            Online
          </span>
        </div>

        <button
          type="button"
          className="rail-upload-btn"
          onClick={() => {
            setRailOpen(false);
            if (!location.pathname.startsWith('/files')) {
              navigate('/files');
              setTimeout(() => uploadTriggerRef.current?.(), 60);
            } else {
              uploadTriggerRef.current?.();
            }
          }}
        >
          <IconUpload size={15} />
          Upload files
        </button>

        {drives.length > 0 && activeDrive && (
          <div className="drive-switcher">
            <div className="drive-select-wrap">
              {activeDrive.encrypted ? <IconLock size={14} /> : <IconCloud size={14} />}
              <select
                value={activeDrive.id}
                onChange={(e) => setActiveDriveId(e.target.value)}
                aria-label="Active drive"
              >
                {drives.map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.name}
                  </option>
                ))}
              </select>
            </div>
            <div className="drive-meta">
              <span>{activeDrive.encrypted ? 'age encrypted' : 'Standard drive'}</span>
              <span className="tabular">{formatBytes(activeDrive.maxFileSize)} / msg</span>
            </div>
          </div>
        )}

        <nav className="nav-groups" aria-label="Main navigation">
          <div className="nav-group">
            <div className="nav-group-label">Storage</div>
            <NavLink to="/files" className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
              <IconFolder size={16} />
              <span>My Files</span>
            </NavLink>
            <NavLink to="/trash" className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
              <IconTrash size={16} />
              <span>Trash</span>
            </NavLink>
          </div>

          <div className="nav-group">
            <div className="nav-group-label">Sync &amp; Tools</div>
            <NavLink to="/backups" className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
              <IconRefresh size={16} />
              <span>Auto-Backup</span>
            </NavLink>
            <NavLink to="/s3" className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
              <IconDatabase size={16} />
              <span>S3 Gateway</span>
            </NavLink>
            <NavLink to="/assistant" className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
              <IconSparkles size={16} />
              <span>AI Assistant</span>
            </NavLink>
          </div>

          <div className="nav-group">
            <div className="nav-group-label">System</div>
            <NavLink to="/settings" className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
              <IconSettings size={16} />
              <span>Settings</span>
            </NavLink>
          </div>
        </nav>

        <div className="rail-footer">
          <div className="rail-status">
            <IconShield size={14} />
            <span>Local loopback</span>
          </div>
          <button
            type="button"
            className="ghost icon-btn"
            onClick={toggleTheme}
            title={theme === 'light' ? 'Switch to dark mode' : 'Switch to light mode'}
            aria-label="Toggle color theme"
          >
            {theme === 'light' ? <IconMoon size={15} /> : <IconSun size={15} />}
          </button>
        </div>
      </aside>

      <div className="workspace">
        <header className="topbar">
          <div className="topbar-left">
            <button
              type="button"
              className="ghost icon-btn mobile-menu-btn"
              onClick={() => setRailOpen(true)}
              aria-label="Open navigation"
            >
              <IconMenu size={18} />
            </button>
            <h1 className="topbar-title">{pageTitle}</h1>
          </div>

          <div className="row">
            {activeDrive && (
              <span className={`badge ${activeDrive.encrypted ? 'accent' : ''}`}>
                {activeDrive.encrypted ? <IconLock size={12} /> : <IconCloud size={12} />}
                {activeDrive.name}
              </span>
            )}
          </div>
        </header>

        <main className={`workspace-body ${isFlushWorkspace ? 'flush' : ''}`}>
          {disconnectInfo && (
            <div style={{ padding: isFlushWorkspace ? '14px 20px 0' : '0 0 16px' }}>
              <div className="warning">
                <strong>Session revocation reported an error:</strong> {disconnectInfo.err}
                <br />
                {disconnectInfo.manualSteps}
              </div>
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
                <div className="page-stack">
                  <EnvSettingsPanel onNotify={notify} />
                  <section className="panel col" style={{ gap: 14 }}>
                    <div>
                      <h2 className="panel-title">Service and session</h2>
                      <p className="panel-subtitle">
                        Closing this browser tab keeps active folder syncs and the S3 gateway running in the background.
                      </p>
                    </div>
                    <div className="notice">{status.sessionNotice}</div>
                    <div className="sub-panel">
                      <div style={{ fontSize: 13, fontWeight: 600, marginBottom: 4 }}>
                        Stopping TeleDrive ({status.os})
                      </div>
                      <div className="muted">{status.stopGuide}</div>
                    </div>
                    <div
                      style={{
                        paddingTop: 12,
                        borderTop: '1px solid var(--border-subtle)',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 12,
                        flexWrap: 'wrap',
                      }}
                    >
                      <div>
                        <div style={{ fontSize: 13.5, fontWeight: 600 }}>Disconnect Telegram session</div>
                        <div className="muted">
                          Revokes this session and wipes local credentials from your OS Keyring.
                        </div>
                      </div>
                      <button type="button" className="danger" onClick={() => void handleDisconnect()}>
                        Disconnect and wipe credentials
                      </button>
                    </div>
                  </section>
                </div>
              }
            />
            <Route path="*" element={<Navigate to="/files" replace />} />
          </Routes>
        </main>
      </div>

      {transfers.length > 0 && !trayDismissed && (
        <div className="transfers-tray">
          <div className="transfers-head" onClick={() => setTrayOpen(!trayOpen)}>
            <span>
              {activeTransfersCount > 0
                ? `Active transfers (${activeTransfersCount})`
                : `Recent transfers (${transfers.length})`}
            </span>
            <div className="row" style={{ gap: 4 }}>
              <IconChevronDown
                size={15}
                className={trayOpen ? '' : 'muted'}
              />
              <button
                type="button"
                className="ghost icon-btn"
                style={{ width: 24, height: 24, padding: 2 }}
                title="Dismiss"
                aria-label="Dismiss transfers"
                onClick={(e) => {
                  e.stopPropagation();
                  setTrayDismissed(true);
                  setTrayOpen(false);
                }}
              >
                <IconX size={13} />
              </button>
            </div>
          </div>
          {trayOpen && (
            <div className="transfers-list">
              {transfers.slice(0, 8).map((t) => {
                const pct =
                  t.bytesTotal > 0
                    ? Math.min(100, Math.round((t.bytesDone / t.bytesTotal) * 100))
                    : t.status === 'completed'
                    ? 100
                    : 0;
                return (
                  <div key={t.id} className="transfer-item">
                    <div className="row" style={{ justifyContent: 'space-between', flexWrap: 'nowrap' }}>
                      <span
                        className="row"
                        style={{
                          gap: 6,
                          flexWrap: 'nowrap',
                          overflow: 'hidden',
                          minWidth: 0,
                        }}
                      >
                        {t.kind === 'upload' ? <IconUpload size={13} /> : <IconDownload size={13} />}
                        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {t.filePath}
                        </span>
                      </span>
                      <span className="muted tabular">
                        {t.status === 'completed' ? 'Done' : t.status === 'failed' ? 'Failed' : `${pct}%`}
                      </span>
                    </div>
                    <div className="progress-track">
                      <div
                        className={`progress-fill ${t.status === 'completed' ? 'ok' : t.status === 'failed' ? 'err' : ''}`}
                        style={{ width: `${pct}%` }}
                      />
                    </div>
                    {t.error && <span style={{ color: 'var(--danger)', fontSize: 12 }}>{t.error}</span>}
                  </div>
                );
              })}
            </div>
          )}
        </div>
      )}

      <div className="toast-stack" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={`toast ${t.kind}`}>
            {t.kind === 'ok' ? <IconCheck size={15} /> : <IconX size={15} />}
            <span>{t.text}</span>
          </div>
        ))}
      </div>
    </div>
  );
};
