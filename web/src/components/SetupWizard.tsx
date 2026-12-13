import React, { useEffect, useState } from 'react';
import { api, AuthStatus, Channel, Drive, formatBytes } from '../api';

interface Props {
  status: AuthStatus;
  onRefresh: () => Promise<void>;
  onComplete: () => void;
}

export const SetupWizard: React.FC<Props> = ({ status, onRefresh, onComplete }) => {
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

  const steps = ['1. API Keys', '2. Sign In', '3. Storage Channel', '4. Encryption & Test'];

  return (
    <div className="center-shell">
      <div className="row" style={{ justifyContent: 'center', marginBottom: 18 }}>
        <div className="brand-title" style={{ fontSize: '1.4rem' }}>
          <div className="brand-logo">TD</div>
          TeleDrive Setup
        </div>
      </div>

      <div className="stepper">
        {steps.map((label, idx) => (
          <div
            key={label}
            className={`step-pill ${idx < stepIndex ? 'done' : idx === stepIndex ? 'active' : ''}`}
          >
            {idx < stepIndex ? '✓ ' : ''}
            {label}
          </div>
        ))}
      </div>

      <div className="card">
        <div className="notice">{status.sessionNotice}</div>
        {(err || status.telegram.error) && (
          <div className="error-box">{err || status.telegram.error}</div>
        )}

        {stage === 'credentials' && (
          <form className="col" onSubmit={handleConnect}>
            <h3>Connect your Telegram App Credentials</h3>
            <p className="muted">
              Get your <code>api_id</code> and <code>api_hash</code> from{' '}
              <a href="https://my.telegram.org" target="_blank" rel="noreferrer" style={{ color: '#60a5fa' }}>
                my.telegram.org
              </a>
              . Encrypted locally via your OS Keyring and never stored in browser storage.
            </p>
            <input
              type="number"
              placeholder="API ID (e.g. 12345678)"
              value={apiId}
              onChange={(e) => setApiId(e.target.value)}
              required
            />
            <input
              type="password"
              placeholder="32-character API Hash"
              value={apiHash}
              onChange={(e) => setApiHash(e.target.value)}
              required
            />
            <button type="submit" disabled={busy}>
              {busy ? 'Connecting...' : 'Continue'}
            </button>
          </form>
        )}

        {stage === 'connecting' && (
          <div className="col" style={{ textAlign: 'center', padding: '18px 0' }}>
            <h3>Connecting to Telegram...</h3>
            <p className="muted">Establishing encrypted MTProto connection.</p>
          </div>
        )}

        {stage === 'method' && (
          <div className="col">
            <h3>Sign in to Telegram</h3>
            <p className="muted">Choose QR code (fastest) or phone number login.</p>
            <button
              disabled={busy}
              onClick={() => void run(async () => { await api.loginQR(); await onRefresh(); })}
              style={{ padding: '12px 16px', fontSize: '0.95rem' }}
            >
              Sign in with QR Code (Recommended)
            </button>
            <div className="muted" style={{ textAlign: 'center' }}>— or use phone number —</div>
            <div className="row">
              <input
                type="text"
                placeholder="+15551234567"
                value={phone}
                onChange={(e) => setPhone(e.target.value)}
                style={{ flex: 1 }}
              />
              <button
                className="secondary"
                disabled={busy}
                onClick={() => void run(async () => { await api.loginPhone(phone); await onRefresh(); })}
              >
                Send Code
              </button>
            </div>
          </div>
        )}

        {stage === 'qr' && (
          <div className="col" style={{ alignItems: 'center', textAlign: 'center' }}>
            <h3>Scan QR Code in Telegram</h3>
            <p className="muted">
              Open Telegram on your phone → <strong>Settings → Devices → Link Desktop Device</strong>.
            </p>
            {status.telegram.qr ? (
              <img
                src={status.telegram.qr}
                alt="Telegram QR login"
                style={{
                  width: 280,
                  height: 280,
                  background: '#fff',
                  padding: 12,
                  borderRadius: 14,
                  imageRendering: 'pixelated',
                }}
              />
            ) : (
              <p className="muted">Generating QR code...</p>
            )}
          </div>
        )}

        {stage === 'code' && (
          <div className="col">
            <h3>Enter Telegram Login Code</h3>
            <div className="row">
              <input
                type="text"
                placeholder="5-digit login code"
                value={code}
                onChange={(e) => setCode(e.target.value)}
                style={{ flex: 1 }}
              />
              <button
                disabled={busy}
                onClick={() => void run(async () => { await api.loginCode(code); setCode(''); await onRefresh(); })}
              >
                Verify Code
              </button>
            </div>
          </div>
        )}

        {stage === 'password' && (
          <div className="col">
            <h3>Two-Step Verification (2FA)</h3>
            <p className="muted">Enter your Telegram cloud password to complete sign-in.</p>
            <div className="row">
              <input
                type="password"
                placeholder="Telegram 2FA password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                style={{ flex: 1 }}
              />
              <button
                disabled={busy}
                onClick={() => void run(async () => { await api.loginPassword(password); setPassword(''); await onRefresh(); })}
              >
                Submit Password
              </button>
            </div>
          </div>
        )}

        {stage === 'channel' && (
          <div className="col">
            <h3>Select or Create Private Storage Channel</h3>
            <p className="muted">TeleDrive only reads and writes inside your selected private channel.</p>
            <div className="row">
              <input
                type="text"
                value={newChannelTitle}
                onChange={(e) => setNewChannelTitle(e.target.value)}
                placeholder="New private channel name"
                style={{ flex: 1 }}
              />
              <button disabled={busy} onClick={handleCreateChannel}>
                Create Private Channel
              </button>
            </div>
            {channels.length > 0 && (
              <div className="col" style={{ marginTop: 10 }}>
                <span className="muted">Existing private channels:</span>
                {channels.map((ch) => (
                  <div
                    key={ch.id}
                    className="row"
                    style={{
                      justifyContent: 'space-between',
                      padding: '10px 12px',
                      background: 'var(--surface-2)',
                      borderRadius: 10,
                    }}
                  >
                    <span>
                      <strong>{ch.title}</strong> <span className="muted">({ch.id})</span>
                    </span>
                    <button className="secondary" disabled={busy} onClick={() => handleSelectChannel(ch.id)}>
                      Use Channel
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        {stage === 'ready' && selectedDrive && (
          <div className="col">
            <h3>Encryption & Test Upload</h3>
            <p className="muted">
              Per-message limit: <strong>{formatBytes(status.telegram.maxFileSizeBytes)}</strong> (
              {status.telegram.isPremium ? 'Telegram Premium' : 'Standard account'}). Larger files split automatically.
            </p>

            {!selectedDrive.encrypted ? (
              <div className="card" style={{ background: 'var(--surface-2)', marginBottom: 4 }}>
                <h4 style={{ marginTop: 0 }}>Optional: Enable age Streaming Encryption</h4>
                <div className="warning">
                  Lost passphrases cannot be reset or recovered. Your recovery key is stored encrypted in your Telegram channel.
                </div>
                <div className="col">
                  <div className="row">
                    <input
                      type="password"
                      placeholder="Recovery passphrase (min 8 chars)"
                      value={passphrase}
                      onChange={(e) => setPassphrase(e.target.value)}
                      style={{ flex: 1 }}
                    />
                    <input
                      type="password"
                      placeholder="Confirm passphrase"
                      value={confirmPassphrase}
                      onChange={(e) => setConfirmPassphrase(e.target.value)}
                      style={{ flex: 1 }}
                    />
                    <button disabled={busy} onClick={handleEnableEncryption}>
                      Enable Encryption
                    </button>
                  </div>
                  <div className="row">
                    <input
                      type="password"
                      placeholder="Or enter existing passphrase (reinstall)"
                      value={recoverPassphrase}
                      onChange={(e) => setRecoverPassphrase(e.target.value)}
                      style={{ flex: 1 }}
                    />
                    <button className="secondary" disabled={busy} onClick={handleRecoverEncryption}>
                      Recover Key
                    </button>
                  </div>
                </div>
              </div>
            ) : (
              <div className="notice">End-to-end encryption is active and unlocked in your OS Keyring.</div>
            )}

            <div className="row" style={{ justifyContent: 'space-between' }}>
              <button className="secondary" disabled={busy} onClick={handleTestUpload}>
                {testUploaded ? '✓ Test File Uploaded' : 'Upload Test File'}
              </button>
              <button onClick={onComplete}>Open My Drive →</button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
};
