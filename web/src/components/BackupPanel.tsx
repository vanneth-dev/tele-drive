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
      await api.updateBackupFolder(f.id, f.scheduleIntervalSec, f.exclusions, f.enabled);
      setMsg(`Saved backup settings for ${f.localPath}`);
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
      setMsg(`Synced ${f.localPath}: ${res.result.uploaded} uploaded, ${res.result.skipped} unchanged, ${res.result.errors} errors.`);
      await load();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div className="card">
      <h2>Automatic Local Folder Backups</h2>
      <div className="notice">
        For security across all browsers (Safari, Firefox, Chrome, Edge), approve local folders using the CLI:
        <pre style={{ marginTop: 8, marginBottom: 0 }}>drive add-folder /path/to/your/folder</pre>
      </div>
      {err && <div className="error-box">{err}</div>}
      {msg && <div className="notice">{msg}</div>}

      {folders.length === 0 ? (
        <p className="muted">No approved backup folders yet. Run <code>drive add-folder &lt;path&gt;</code> and refresh.</p>
      ) : (
        folders.map((f) => (
          <div key={f.id} className="card" style={{ background: 'var(--surface-2)' }}>
            <div className="row" style={{ justifyContent: 'space-between', marginBottom: 10 }}>
              <strong>{f.localPath}</strong>
              <span className="muted">Last sync: {f.lastSyncAt ? new Date(f.lastSyncAt).toLocaleString() : 'Never'}</span>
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
