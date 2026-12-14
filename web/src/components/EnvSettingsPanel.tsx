import React, { useCallback, useEffect, useState } from 'react';
import { api, EnvConfigState, EnvSettings } from '../api';
import { IconRefresh } from './Icons';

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
      <section className="panel col">
        <h2 className="panel-title">Environment configuration</h2>
        <p className="muted" style={{ margin: 0 }}>
          Loading .env settings...
        </p>
      </section>
    );
  }

  return (
    <section className="panel col" style={{ gap: 14 }}>
      <div className="panel-header" style={{ marginBottom: 0 }}>
        <div>
          <div className="row" style={{ gap: 8 }}>
            <h2 className="panel-title">Environment configuration</h2>
            <span className={`badge ${state.exists ? 'ok' : 'accent'}`}>
              {state.exists ? 'Configured' : 'Using defaults'}
            </span>
          </div>
          <p className="panel-subtitle">
            File: <code>{state.path}</code> (also editable via <code>drive env edit</code> or <code>drive setup</code>)
          </p>
        </div>

        <div className="segmented" role="group" aria-label="Editor mode">
          <button
            type="button"
            className={mode === 'form' ? 'active' : ''}
            onClick={() => setMode('form')}
          >
            Form
          </button>
          <button
            type="button"
            className={mode === 'raw' ? 'active' : ''}
            onClick={() => setMode('raw')}
          >
            Raw .env
          </button>
        </div>
      </div>

      {restartNotice && (
        <div className="warning">
          <strong>Restart required:</strong> Changes were saved to <code>{state.path}</code>. Restart TeleDrive for new
          ports or database settings to take effect.
        </div>
      )}

      <form className="col" style={{ gap: 14 }} onSubmit={(e) => void handleSave(e)}>
        {mode === 'form' ? (
          <>
            <div className="form-grid-3">
              <label className="field-label">
                Web UI port (PORT)
                <input
                  type="number"
                  min={1}
                  max={65535}
                  value={form.port}
                  onChange={(e) => setForm({ ...form, port: Number(e.target.value) })}
                  required
                />
              </label>
              <label className="field-label">
                S3 gateway port (S3_PORT)
                <input
                  type="number"
                  min={1}
                  max={65535}
                  value={form.s3Port}
                  onChange={(e) => setForm({ ...form, s3Port: Number(e.target.value) })}
                  required
                />
              </label>
              <label className="field-label">
                Database driver (DB_TYPE)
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
              <div className="sub-panel col" style={{ gap: 12 }}>
                <label className="field-label">
                  DATABASE_URL (optional — overrides individual fields below)
                  <input
                    type="text"
                    placeholder="postgres://postgres:postgres@127.0.0.1:5432/teledrive?sslmode=disable"
                    value={form.databaseUrl}
                    onChange={(e) => setForm({ ...form, databaseUrl: e.target.value })}
                  />
                </label>

                <div className="form-grid-3">
                  <label className="field-label">
                    DB_HOST
                    <input
                      type="text"
                      value={form.dbHost}
                      onChange={(e) => setForm({ ...form, dbHost: e.target.value })}
                    />
                  </label>
                  <label className="field-label">
                    DB_PORT
                    <input
                      type="text"
                      value={form.dbPort}
                      onChange={(e) => setForm({ ...form, dbPort: e.target.value })}
                    />
                  </label>
                  <label className="field-label">
                    DB_SSLMODE
                    <input
                      type="text"
                      value={form.dbSslMode}
                      onChange={(e) => setForm({ ...form, dbSslMode: e.target.value })}
                    />
                  </label>
                </div>

                <div className="form-grid-3">
                  <label className="field-label">
                    DB_USER
                    <input
                      type="text"
                      value={form.dbUser}
                      onChange={(e) => setForm({ ...form, dbUser: e.target.value })}
                    />
                  </label>
                  <label className="field-label">
                    DB_PASSWORD
                    <input
                      type="password"
                      value={form.dbPassword}
                      onChange={(e) => setForm({ ...form, dbPassword: e.target.value })}
                    />
                  </label>
                  <label className="field-label">
                    DB_NAME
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
          <label className="field-label">
            Raw .env contents (custom variables are preserved)
            <textarea
              value={raw}
              onChange={(e) => setRaw(e.target.value)}
              rows={12}
              spellCheck={false}
              className="mono"
              style={{
                fontSize: 12.5,
                width: '100%',
                background: 'var(--bg-code)',
                color: 'var(--ink-code)',
                resize: 'vertical',
              }}
            />
          </label>
        )}

        <div className="row" style={{ gap: 8 }}>
          <button type="submit" disabled={saving}>
            {saving ? 'Saving...' : 'Save .env'}
          </button>
          <button type="button" className="secondary" disabled={saving} onClick={() => void load()}>
            <IconRefresh size={14} />
            Reload from disk
          </button>
        </div>
      </form>
    </section>
  );
};
