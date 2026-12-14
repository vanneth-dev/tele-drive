import React, { useEffect, useState } from 'react';
import { api, BackupFolder } from '../api';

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
    <div className="card">
      <h2>Automatic Folder Sync &amp; Backups (PC ⇔ Cloud ⇔ PC)</h2>
      <div className="notice">
        Approve a local folder on each PC using the same <code>--remote</code> cloud folder to keep PC(1) ⇔ Cloud ⇔ PC(2) in sync:
        <pre style={{ marginTop: 8, marginBottom: 0 }}>
          drive add-folder --remote backups/shared /path/to/your/folder
        </pre>
      </div>
      {err && <div className="error-box">{err}</div>}
      {msg && <div className="notice">{msg}</div>}

      {folders.length === 0 ? (
        <p className="muted">No approved sync folders yet. Run <code>drive add-folder &lt;path&gt;</code> and refresh.</p>
      ) : (
        folders.map((f) => (
          <div key={f.id} className="card col" style={{ background: 'var(--surface-2)', gap: 10 }}>
            <div className="row" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
              <div className="row" style={{ gap: 8, alignItems: 'center' }}>
                <strong>{f.localPath}</strong>
                <span className="badge accent">
                  {f.syncMode === 'backup' ? 'PC → Cloud (Backup)' : 'PC ⇔ Cloud ⇔ PC (Two-Way)'}
                </span>
              </div>
              <span className="muted">Last sync: {f.lastSyncAt ? new Date(f.lastSyncAt).toLocaleString() : 'Never'}</span>
            </div>

            <div className="row" style={{ gap: 10 }}>
              <label className="row" style={{ gap: 6 }}>
                Mode:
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
                  <option value="bidirectional">Two-Way Sync (PC ⇔ Cloud ⇔ PC)</option>
                  <option value="backup">Backup Only (PC → Cloud)</option>
                </select>
              </label>

              <label className="row" style={{ gap: 6, flex: 1, minWidth: 220 }}>
                Cloud folder:
                <input
                  type="text"
                  value={f.remotePrefix || ''}
                  placeholder="backups/shared"
                  onChange={(e) =>
                    setFolders((prev) =>
                      prev.map((x) => (x.id === f.id ? { ...x, remotePrefix: e.target.value } : x))
                    )
                  }
                  style={{ flex: 1 }}
                />
              </label>
            </div>

            <div className="row">
              <label className="row">
                <input
                  type="checkbox"
                  checked={f.enabled}
                  onChange={(e) => setFolders((prev) => prev.map((x) => (x.id === f.id ? { ...x, enabled: e.target.checked } : x)))}
                />
                Enabled
              </label>
              <label className="row">
                Interval (sec):
                <input
                  type="number"
                  min={10}
                  value={f.scheduleIntervalSec}
                  onChange={(e) => setFolders((prev) => prev.map((x) => (x.id === f.id ? { ...x, scheduleIntervalSec: Number(e.target.value) } : x)))}
                  style={{ width: 90 }}
                />
              </label>
              <input
                type="text"
                placeholder="Exclusions (comma-separated globs)"
                value={f.exclusions.join(', ')}
                onChange={(e) =>
                  setFolders((prev) =>
                    prev.map((x) =>
                      x.id === f.id ? { ...x, exclusions: e.target.value.split(',').map((s) => s.trim()).filter(Boolean) } : x
                    )
                  )
                }
                style={{ flex: 1, minWidth: 220 }}
              />
              <button onClick={() => void handleSave(f)}>Save</button>
              <button className="secondary" onClick={() => void handleSync(f)}>Sync Now</button>
              <button className="danger" onClick={() => void api.deleteBackupFolder(f.id).then(load)}>Remove</button>
            </div>
          </div>
        ))
      )}
    </div>
  );
};
