import React, { useEffect, useState } from 'react';
import { api, AuthStatus, Channel, Drive, formatBytes } from '../api';
import { IconCheck, IconLock, IconLogo, IconMoon, IconSun } from './Icons';

interface Props {
  status: AuthStatus;
  theme?: 'light' | 'dark';
  onToggleTheme?: () => void;
  onRefresh: () => Promise<void>;
  onComplete: () => void;
}

export const SetupWizard: React.FC<Props> = ({ status, theme = 'light', onToggleTheme, onRefresh, onComplete }) => {
  const [apiId, setApiId] = useState('');
  const [apiHash, setApiHash] = useState('');
  const [phone, setPhone] = useState('');
  const [code, setCode] = useState('');
  const [password, setPassword] = useState('');
  const [channels, setChannels] = useState<Channel[]>([]);
  const [newChannelTitle, setNewChannelTitle] = useState('TeleDrive Storage');
  const [selectedDrive, setSelectedDrive] = useState<Drive | null>(null);
  const [passphrase, setPassphrase] = useState('');
  const [confirmPassphrase, setConfirmPassphrase] = useState('');
  const [recoverPassphrase, setRecoverPassphrase] = useState('');
  const [testUploaded, setTestUploaded] = useState(false);
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);

  const stage = status.telegram.stage;

  const stepIndex =
    stage === 'credentials' || stage === 'connecting'
      ? 0
      : stage === 'method' || stage === 'qr' || stage === 'code' || stage === 'password'
      ? 1
      : stage === 'channel'
      ? 2
      : 3;

  useEffect(() => {
    if (stage === 'connecting' || stage === 'qr') {
      const id = setInterval(() => {
        void onRefresh();
      }, 2000);
      return () => clearInterval(id);
    }
  }, [stage, onRefresh]);

  useEffect(() => {
    if (stage === 'channel') {
      api.listChannels().then((r) => setChannels(r.channels || [])).catch(() => {});
    }
  }, [stage]);

  const run = async (fn: () => Promise<void>) => {
    setErr('');
    setBusy(true);
    try {
      await fn();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleConnect = (e: React.FormEvent) => {
    e.preventDefault();
    void run(async () => {
      await api.connect(Number(apiId), apiHash.trim());
      setApiId('');
      setApiHash('');
      await onRefresh();
    });
  };

  const handleCreateChannel = () => {
    void run(async () => {
      const res = await api.createChannel(newChannelTitle);
      setSelectedDrive(res.drive);
      await onRefresh();
    });
  };

  const handleSelectChannel = (id: string) => {
    void run(async () => {
      const res = await api.selectChannel(id);
      setSelectedDrive(res.drive);
      await onRefresh();
    });
  };

  const handleEnableEncryption = () => {
    if (!selectedDrive) return;
    if (passphrase.length < 8) {
      setErr('Passphrase must be at least 8 characters.');
      return;
    }
    if (passphrase !== confirmPassphrase) {
      setErr('Passphrases do not match.');
      return;
    }
    void run(async () => {
      const res = await api.enableEncryption(selectedDrive.id, passphrase);
      setSelectedDrive(res.drive);
      setPassphrase('');
      setConfirmPassphrase('');
    });
  };

  const handleRecoverEncryption = () => {
    if (!selectedDrive) return;
    void run(async () => {
      const res = await api.recoverEncryption(selectedDrive.id, recoverPassphrase);
      setSelectedDrive(res.drive);
      setRecoverPassphrase('');
    });
  };

  const handleTestUpload = () => {
    if (!selectedDrive) return;
    void run(async () => {
      const file = new File(
        [`TeleDrive setup verification (${new Date().toISOString()})\n`],
        'teledrive-setup-test.txt',
        { type: 'text/plain' }
      );
      await api.uploadFile(selectedDrive.id, '', file);
      setTestUploaded(true);
    });
  };

  const steps = ['API keys', 'Sign in', 'Channel', 'Encryption'];

  return (
    <div className="auth-backdrop">
      <div className="auth-shell">
        <div className="auth-header">
          <div className="brand-mark">
            <div className="brand-emblem">
              <IconLogo size={16} />
            </div>
            <span>TeleDrive Setup</span>
          </div>
          {onToggleTheme && (
            <button
              type="button"
              className="ghost icon-btn"
              onClick={onToggleTheme}
              title={theme === 'light' ? 'Switch to dark mode' : 'Switch to light mode'}
              aria-label="Toggle color theme"
            >
              {theme === 'light' ? <IconMoon size={16} /> : <IconSun size={16} />}
            </button>
          )}
        </div>

        <div className="stepper" aria-label="Setup steps">
          {steps.map((label, idx) => (
            <div
              key={label}
              className={`step-item ${idx < stepIndex ? 'done' : idx === stepIndex ? 'active' : ''}`}
            >
              <span className="step-num">
                {idx < stepIndex ? <IconCheck size={12} /> : idx + 1}
              </span>
              <span>{label}</span>
            </div>
          ))}
        </div>

        <div className="auth-card">
          <div className="notice">{status.sessionNotice}</div>
          {(err || status.telegram.error) && (
            <div className="error-box">{err || status.telegram.error}</div>
          )}

          {stage === 'credentials' && (
            <form className="col" onSubmit={handleConnect}>
              <div>
                <h2>Connect Telegram app credentials</h2>
                <p className="panel-subtitle">
                  Create an app at{' '}
                  <a href="https://my.telegram.org" target="_blank" rel="noreferrer">
                    my.telegram.org
                  </a>{' '}
                  to get your <code>api_id</code> and <code>api_hash</code>. Stored locally in your OS Keyring.
                </p>
              </div>
              <label className="field-label">
                API ID
                <input
                  type="number"
                  placeholder="12345678"
                  value={apiId}
                  onChange={(e) => setApiId(e.target.value)}
                  required
                />
              </label>
              <label className="field-label">
                API Hash
                <input
                  type="password"
                  placeholder="32-character hash"
                  value={apiHash}
                  onChange={(e) => setApiHash(e.target.value)}
                  required
                />
              </label>
              <div style={{ marginTop: 4 }}>
                <button type="submit" disabled={busy}>
                  {busy ? 'Connecting...' : 'Continue'}
                </button>
              </div>
            </form>
          )}

          {stage === 'connecting' && (
            <div className="col" style={{ textAlign: 'center', padding: '18px 0' }}>
              <h2>Connecting to Telegram...</h2>
              <p className="muted" style={{ margin: 0 }}>
                Establishing an encrypted MTProto session.
              </p>
            </div>
          )}

          {stage === 'method' && (
            <div className="col" style={{ gap: 14 }}>
              <div>
                <h2>Sign in to Telegram</h2>
                <p className="panel-subtitle">Scan a QR code from your phone, or sign in with your phone number.</p>
              </div>
              <button
                type="button"
                disabled={busy}
                onClick={() =>
                  void run(async () => {
                    await api.loginQR();
                    await onRefresh();
                  })
                }
                style={{ padding: '11px 16px' }}
              >
                Sign in with QR code
              </button>
              <div className="muted" style={{ textAlign: 'center', fontSize: 12 }}>
                or use your phone number
              </div>
              <div className="row">
                <input
                  type="text"
                  placeholder="+15551234567"
                  value={phone}
                  onChange={(e) => setPhone(e.target.value)}
                  style={{ flex: 1 }}
                />
                <button
                  type="button"
                  className="secondary"
                  disabled={busy}
                  onClick={() =>
                    void run(async () => {
                      await api.loginPhone(phone);
                      await onRefresh();
                    })
                  }
                >
                  Send code
                </button>
              </div>
            </div>
          )}

          {stage === 'qr' && (
            <div className="col" style={{ alignItems: 'center', textAlign: 'center', gap: 14 }}>
              <div>
                <h2>Scan QR code in Telegram</h2>
                <p className="panel-subtitle">
                  Open Telegram on your phone, then go to <strong>Settings &gt; Devices &gt; Link Desktop Device</strong>.
                </p>
              </div>
              {status.telegram.qr ? (
                <div className="qr-frame">
                  <img src={status.telegram.qr} alt="Telegram QR login" />
                </div>
              ) : (
                <p className="muted">Generating QR code...</p>
              )}
            </div>
          )}

          {stage === 'code' && (
            <div className="col">
              <h2>Enter Telegram login code</h2>
              <div className="row">
                <input
                  type="text"
                  placeholder="5-digit code"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  style={{ flex: 1 }}
                />
                <button
                  type="button"
                  disabled={busy}
                  onClick={() =>
                    void run(async () => {
                      await api.loginCode(code);
                      setCode('');
                      await onRefresh();
                    })
                  }
                >
                  Verify code
                </button>
              </div>
            </div>
          )}

          {stage === 'password' && (
            <div className="col">
              <div>
                <h2>Two-step verification</h2>
                <p className="panel-subtitle">Enter your Telegram cloud password to finish signing in.</p>
              </div>
              <div className="row">
                <input
                  type="password"
                  placeholder="Cloud password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  style={{ flex: 1 }}
                />
                <button
                  type="button"
                  disabled={busy}
                  onClick={() =>
                    void run(async () => {
                      await api.loginPassword(password);
                      setPassword('');
                      await onRefresh();
                    })
                  }
                >
                  Submit password
                </button>
              </div>
            </div>
          )}

          {stage === 'channel' && (
            <div className="col" style={{ gap: 14 }}>
              <div>
                <h2>Choose a private storage channel</h2>
                <p className="panel-subtitle">
                  TeleDrive only reads and writes files inside the private channel you select here.
                </p>
              </div>
              <div className="row">
                <input
                  type="text"
                  value={newChannelTitle}
                  onChange={(e) => setNewChannelTitle(e.target.value)}
                  placeholder="New private channel name"
                  style={{ flex: 1 }}
                />
                <button type="button" disabled={busy} onClick={handleCreateChannel}>
                  Create channel
                </button>
              </div>
              {channels.length > 0 && (
                <div className="col" style={{ gap: 8 }}>
                  <div className="muted" style={{ fontWeight: 500 }}>
                    Existing private channels
                  </div>
                  {channels.map((ch) => (
                    <div key={ch.id} className="channel-row">
                      <div>
                        <strong style={{ fontSize: 13.5 }}>{ch.title}</strong>{' '}
                        <span className="muted mono" style={{ fontSize: 12 }}>
                          {ch.id}
                        </span>
                      </div>
                      <button
                        type="button"
                        className="secondary"
                        disabled={busy}
                        onClick={() => handleSelectChannel(ch.id)}
                      >
                        Use channel
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          {stage === 'ready' && selectedDrive && (
            <div className="col" style={{ gap: 14 }}>
              <div>
                <h2>Encryption and test upload</h2>
                <p className="panel-subtitle">
                  Per-message limit: <strong>{formatBytes(status.telegram.maxFileSizeBytes)}</strong> (
                  {status.telegram.isPremium ? 'Telegram Premium' : 'Standard account'}). Larger files split
                  automatically.
                </p>
              </div>

              {!selectedDrive.encrypted ? (
                <div className="sub-panel col" style={{ gap: 12 }}>
                  <div className="row" style={{ gap: 7, fontWeight: 600 }}>
                    <IconLock size={15} />
                    <span>Optional: Enable age streaming encryption</span>
                  </div>
                  <div className="warning">
                    Lost passphrases cannot be reset or recovered. Your recovery key is stored encrypted inside your
                    Telegram channel.
                  </div>
                  <div className="form-grid-2">
                    <input
                      type="password"
                      placeholder="Recovery passphrase (min 8 chars)"
                      value={passphrase}
                      onChange={(e) => setPassphrase(e.target.value)}
                    />
                    <input
                      type="password"
                      placeholder="Confirm passphrase"
                      value={confirmPassphrase}
                      onChange={(e) => setConfirmPassphrase(e.target.value)}
                    />
                  </div>
                  <div>
                    <button type="button" disabled={busy} onClick={handleEnableEncryption}>
                      Enable encryption
                    </button>
                  </div>
                  <div
                    className="row"
                    style={{ paddingTop: 10, borderTop: '1px solid var(--border-subtle)' }}
                  >
                    <input
                      type="password"
                      placeholder="Existing passphrase (reinstall)"
                      value={recoverPassphrase}
                      onChange={(e) => setRecoverPassphrase(e.target.value)}
                      style={{ flex: 1 }}
                    />
                    <button type="button" className="secondary" disabled={busy} onClick={handleRecoverEncryption}>
                      Recover key
                    </button>
                  </div>
                </div>
              ) : (
                <div className="notice">End-to-end encryption is active and unlocked in your OS Keyring.</div>
              )}

              <div className="row" style={{ justifyContent: 'space-between', marginTop: 4 }}>
                <button type="button" className="secondary" disabled={busy} onClick={handleTestUpload}>
                  {testUploaded ? (
                    <>
                      <IconCheck size={14} />
                      Test file uploaded
                    </>
                  ) : (
                    'Upload test file'
                  )}
                </button>
                <button type="button" onClick={onComplete}>
                  Open My Drive
                </button>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
