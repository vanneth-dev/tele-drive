import React, { useCallback, useEffect, useState } from 'react';
import { api, EnvConfigState, EnvSettings } from '../api';

interface EnvSettingsPanelProps {
  onNotify: (kind: 'ok' | 'err', text: string) => void;
}

export const EnvSettingsPanel: React.FC<EnvSettingsPanelProps> = ({ onNotify }) => {
  const [state, setState] = useState<EnvConfigState | null>(null);
  const [mode, setMode] = useState<'form' | 'raw'>('form');
  const [form, setForm] = useState<EnvSettings | null>(null);
  const [raw, setRaw] = useState('');
  const [saving, setSaving] = useState(false);
  const [restartNotice, setRestartNotice] = useState(false);

  const load = useCallback(async () => {
    try {
      const res = await api.getEnvConfig();
      setState(res);
      setForm(res.settings);
      setRaw(res.raw);
    } catch (e) {
      onNotify('err', e instanceof Error ? e.message : String(e));
    }
  }, [onNotify]);

  useEffect(() => {
    void load();
  }, [load]);

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form) return;
    setSaving(true);
    try {
      const updated =
        mode === 'raw' ? await api.saveEnvRaw(raw) : await api.saveEnvStructured(form);
      setState(updated);
      setForm(updated.settings);
      setRaw(updated.raw);
      setRestartNotice(true);
      onNotify('ok', `Saved .env to ${updated.path}`);
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    } finally {
      setSaving(false);
    }
  };

  if (!state || !form) {
    return (
      <div className="card col">
        <h2>Environment Configuration (.env)</h2>
        <p className="muted" style={{ margin: 0 }}>
          Loading .env settings...
        </p>
      </div>
    );
  }

  return (
    <div className="card col">
      <div className="row" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
        <div className="row" style={{ gap: 8, alignItems: 'center' }}>
          <h2 style={{ margin: 0 }}>Environment Configuration (.env)</h2>
          <span className={`badge ${state.exists ? 'ok' : 'accent'}`}>
            {state.exists ? 'Configured' : 'Using Defaults'}
          </span>
        </div>
        <div className="row" style={{ gap: 6 }}>
          <button
            type="button"
            className={mode === 'form' ? '' : 'secondary'}
            onClick={() => setMode('form')}
          >
            Form Editor
          </button>
          <button
            type="button"
            className={mode === 'raw' ? '' : 'secondary'}
            onClick={() => setMode('raw')}
          >
            Raw .env
          </button>
        </div>
      </div>

      <p className="muted" style={{ margin: 0, fontSize: '0.85rem' }}>
        File: <code>{state.path}</code> (also editable from terminal via <code>drive env edit</code>{' '}
        or <code>drive setup</code>)
      </p>

      {restartNotice && (
        <div className="warning">
          <strong>Restart required:</strong> Changes were saved to <code>{state.path}</code>.
          Restart TeleDrive for new ports or database settings to take effect.
        </div>
      )}

      <form className="col" onSubmit={(e) => void handleSave(e)}>
        {mode === 'form' ? (
          <>
            <div className="row" style={{ gap: 12 }}>
              <label className="col" style={{ flex: 1, gap: 4 }}>
                <span className="muted" style={{ fontSize: '0.82rem' }}>
                  Web UI Port (PORT)
                </span>
                <input
                  type="number"
                  min={1}
                  max={65535}
                  value={form.port}
                  onChange={(e) => setForm({ ...form, port: Number(e.target.value) })}
                  required
                />
              </label>
              <label className="col" style={{ flex: 1, gap: 4 }}>
                <span className="muted" style={{ fontSize: '0.82rem' }}>
                  S3 Gateway Port (S3_PORT)
                </span>
                <input
                  type="number"
                  min={1}
                  max={65535}
                  value={form.s3Port}
                  onChange={(e) => setForm({ ...form, s3Port: Number(e.target.value) })}
                  required
                />
              </label>
              <label className="col" style={{ flex: 1, gap: 4 }}>
                <span className="muted" style={{ fontSize: '0.82rem' }}>
                  Database Driver (DB_TYPE)
                </span>
                <select
                  value={form.dbType}
                  onChange={(e) => setForm({ ...form, dbType: e.target.value })}
                >
                  <option value="sqlite">sqlite (local file, default)</option>
                  <option value="pgsql">pgsql (PostgreSQL)</option>
                </select>
              </label>
            </div>

            {form.dbType === 'pgsql' && (
              <div className="col" style={{ gap: 10 }}>
                <label className="col" style={{ gap: 4 }}>
                  <span className="muted" style={{ fontSize: '0.82rem' }}>
                    DATABASE_URL (optional — overrides individual host/user/db fields below)
                  </span>
                  <input
                    type="text"
                    placeholder="postgres://postgres:postgres@127.0.0.1:5432/teledrive?sslmode=disable"
                    value={form.databaseUrl}
                    onChange={(e) => setForm({ ...form, databaseUrl: e.target.value })}
                  />
                </label>

                <div className="row" style={{ gap: 12 }}>
                  <label className="col" style={{ flex: 2, gap: 4 }}>
                    <span className="muted" style={{ fontSize: '0.82rem' }}>
                      DB_HOST
                    </span>
                    <input
                      type="text"
                      value={form.dbHost}
                      onChange={(e) => setForm({ ...form, dbHost: e.target.value })}
                    />
                  </label>
                  <label className="col" style={{ flex: 1, gap: 4 }}>
                    <span className="muted" style={{ fontSize: '0.82rem' }}>
                      DB_PORT
                    </span>
                    <input
                      type="text"
                      value={form.dbPort}
                      onChange={(e) => setForm({ ...form, dbPort: e.target.value })}
                    />
                  </label>
                  <label className="col" style={{ flex: 1, gap: 4 }}>
                    <span className="muted" style={{ fontSize: '0.82rem' }}>
                      DB_SSLMODE
                    </span>
                    <input
                      type="text"
                      value={form.dbSslMode}
                      onChange={(e) => setForm({ ...form, dbSslMode: e.target.value })}
                    />
                  </label>
                </div>

                <div className="row" style={{ gap: 12 }}>
                  <label className="col" style={{ flex: 1, gap: 4 }}>
                    <span className="muted" style={{ fontSize: '0.82rem' }}>
                      DB_USER
                    </span>
                    <input
                      type="text"
                      value={form.dbUser}
                      onChange={(e) => setForm({ ...form, dbUser: e.target.value })}
                    />
                  </label>
                  <label className="col" style={{ flex: 1, gap: 4 }}>
                    <span className="muted" style={{ fontSize: '0.82rem' }}>
                      DB_PASSWORD
                    </span>
                    <input
                      type="password"
                      value={form.dbPassword}
                      onChange={(e) => setForm({ ...form, dbPassword: e.target.value })}
                    />
                  </label>
                  <label className="col" style={{ flex: 1, gap: 4 }}>
                    <span className="muted" style={{ fontSize: '0.82rem' }}>
                      DB_NAME
                    </span>
                    <input
                      type="text"
                      value={form.dbName}
                      onChange={(e) => setForm({ ...form, dbName: e.target.value })}
                    />
                  </label>
                </div>
              </div>
            )}
          </>
        ) : (
          <label className="col" style={{ gap: 6 }}>
            <span className="muted" style={{ fontSize: '0.82rem' }}>
              Edit raw <code>.env</code> contents (custom variables are supported):
            </span>
            <textarea
              value={raw}
              onChange={(e) => setRaw(e.target.value)}
              rows={12}
              spellCheck={false}
              style={{
                fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace',
                fontSize: '0.84rem',
                width: '100%',
                padding: '10px 12px',
                borderRadius: 8,
                border: '1px solid var(--border, #2a3342)',
                background: 'var(--bg-elevated, #0f141d)',
                color: 'inherit',
                resize: 'vertical',
              }}
            />
          </label>
        )}

        <div className="row" style={{ gap: 8 }}>
          <button type="submit" disabled={saving}>
            {saving ? 'Saving...' : 'Save .env'}
          </button>
          <button
            type="button"
            className="secondary"
            disabled={saving}
            onClick={() => void load()}
          >
            Reload from Disk
          </button>
        </div>
      </form>
    </div>
  );
};
