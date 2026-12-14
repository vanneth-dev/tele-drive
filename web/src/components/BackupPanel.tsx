import React, { useEffect, useState } from 'react';
import { api, BackupFolder } from '../api';
import { IconFolder, IconRefresh, IconTrash } from './Icons';

export const BackupPanel: React.FC = () => {
  const [folders, setFolders] = useState<BackupFolder[]>([]);
  const [msg, setMsg] = useState('');
  const [err, setErr] = useState('');

  const load = async () => {
    try {
      const res = await api.listBackupFolders();
      setFolders(res.folders || []);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const handleSave = async (f: BackupFolder) => {
    setErr('');
    setMsg('');
    try {
      await api.updateBackupFolder(
        f.id,
        f.scheduleIntervalSec,
        f.exclusions,
        f.enabled,
        f.syncMode || 'bidirectional',
        f.remotePrefix || ''
      );
      setMsg(`Saved sync settings for ${f.localPath}`);
      await load();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const handleSync = async (f: BackupFolder) => {
    setErr('');
    setMsg('');
    try {
      const res = await api.syncBackupFolder(f.id);
      const r = res.result;
      setMsg(
        `Synced ${f.localPath}: ${r.uploaded} uploaded, ${r.downloaded} downloaded, ${r.deleted} deleted, ${r.conflicts} conflicts, ${r.skipped} unchanged, ${r.errors} errors.`
      );
      await load();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div className="page-full">
      <section className="panel" style={{ padding: '12px 16px' }}>
        <div className="row" style={{ justifyContent: 'space-between', gap: 12 }}>
          <div>
            <h2 className="panel-title">Automatic folder sync and backups</h2>
            <p className="panel-subtitle">
              Approve a local folder on each computer with the same <code>--remote</code> cloud folder to keep machines
              in sync.
            </p>
          </div>
          <code style={{ padding: '6px 10px', fontSize: 12 }}>
            drive add-folder --remote backups/shared /path/to/folder
          </code>
        </div>
      </section>

      {err && <div className="error-box">{err}</div>}
      {msg && <div className="notice">{msg}</div>}

      {folders.length === 0 ? (
        <section className="panel" style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
          <div style={{ textAlign: 'center', maxWidth: 420 }}>
            <div style={{ fontWeight: 600, marginBottom: 4 }}>No approved sync folders yet</div>
            <div className="muted">
              Run <code>drive add-folder &lt;path&gt;</code> in your terminal, then refresh this page.
            </div>
          </div>
        </section>
      ) : (
        <div className="auto-grid-2">
          {folders.map((f) => (
            <div key={f.id} className="panel col" style={{ gap: 12 }}>
                <div className="row" style={{ justifyContent: 'space-between' }}>
                  <div className="row" style={{ gap: 10 }}>
                    <span className="ft-chip folder">
                      <IconFolder size={16} />
                    </span>
                    <div>
                      <div className="mono" style={{ fontSize: 13, fontWeight: 600 }}>
                        {f.localPath}
                      </div>
                      <div className="muted tabular" style={{ fontSize: 12 }}>
                        Last sync: {f.lastSyncAt ? new Date(f.lastSyncAt).toLocaleString() : 'Never'}
                      </div>
                    </div>
                  </div>
                  <div className="row" style={{ gap: 8 }}>
                    <span className="badge accent">
                      {f.syncMode === 'backup' ? 'Backup only' : 'Two-way sync'}
                    </span>
                    <span className={`badge ${f.enabled ? 'ok' : ''}`}>
                      {f.enabled ? 'Enabled' : 'Paused'}
                    </span>
                  </div>
                </div>

                <div className="form-grid-3">
                  <label className="field-label">
                    Sync mode
                    <select
                      value={f.syncMode || 'bidirectional'}
                      onChange={(e) =>
                        setFolders((prev) =>
                          prev.map((x) =>
                            x.id === f.id
                              ? { ...x, syncMode: e.target.value as 'bidirectional' | 'backup' }
                              : x
                          )
                        )
                      }
                    >
                      <option value="bidirectional">Two-way sync (PC ⇔ Cloud ⇔ PC)</option>
                      <option value="backup">Backup only (PC → Cloud)</option>
                    </select>
                  </label>

                  <label className="field-label">
                    Cloud folder
                    <input
                      type="text"
                      value={f.remotePrefix || ''}
                      placeholder="backups/shared"
                      onChange={(e) =>
                        setFolders((prev) =>
                          prev.map((x) => (x.id === f.id ? { ...x, remotePrefix: e.target.value } : x))
                        )
                      }
                    />
                  </label>

                  <label className="field-label">
                    Interval (seconds)
                    <input
                      type="number"
                      min={10}
                      value={f.scheduleIntervalSec}
                      onChange={(e) =>
                        setFolders((prev) =>
                          prev.map((x) =>
                            x.id === f.id ? { ...x, scheduleIntervalSec: Number(e.target.value) } : x
                          )
                        )
                      }
                    />
                  </label>
                </div>

                <label className="field-label">
                  Exclusions (comma-separated globs)
                  <input
                    type="text"
                    placeholder="node_modules, .DS_Store, *.tmp"
                    value={f.exclusions.join(', ')}
                    onChange={(e) =>
                      setFolders((prev) =>
                        prev.map((x) =>
                          x.id === f.id
                            ? {
                                ...x,
                                exclusions: e.target.value
                                  .split(',')
                                  .map((s) => s.trim())
                                  .filter(Boolean),
                              }
                            : x
                        )
                      )
                    }
                  />
                </label>

                <div
                  className="row"
                  style={{
                    justifyContent: 'space-between',
                    paddingTop: 10,
                    borderTop: '1px solid var(--border-subtle)',
                  }}
                >
                  <label className="row" style={{ gap: 7, fontSize: 13, fontWeight: 500, cursor: 'pointer' }}>
                    <input
                      type="checkbox"
                      checked={f.enabled}
                      onChange={(e) =>
                        setFolders((prev) =>
                          prev.map((x) => (x.id === f.id ? { ...x, enabled: e.target.checked } : x))
                        )
                      }
                    />
                    Scheduled sync enabled
                  </label>

                  <div className="row" style={{ gap: 8 }}>
                    <button type="button" onClick={() => void handleSave(f)}>
                      Save settings
                    </button>
                    <button type="button" className="secondary" onClick={() => void handleSync(f)}>
                      <IconRefresh size={14} />
                      Sync now
                    </button>
                    <button
                      type="button"
                      className="danger-ghost"
                      onClick={() => void api.deleteBackupFolder(f.id).then(load)}
                    >
                      <IconTrash size={14} />
                      Remove
                    </button>
                  </div>
                </div>
              </div>
          ))}
        </div>
      )}
    </div>
  );
};
