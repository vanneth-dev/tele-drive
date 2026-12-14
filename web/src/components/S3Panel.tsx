import React, { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { api, CreatedS3Key, Drive, S3Key, S3Status } from '../api';
import { IconCheck, IconCopy, IconFolderPlus, IconSparkles } from './Icons';

type GuideTab = 'nextjs' | 'go' | 'python' | 'laravel' | 'awscli' | 'rclone';

export const S3Panel: React.FC = () => {
  const [status, setStatus] = useState<S3Status | null>(null);
  const [keys, setKeys] = useState<S3Key[]>([]);
  const [drives, setDrives] = useState<Drive[]>([]);
  const [label, setLabel] = useState('');
  const [createdKey, setCreatedKey] = useState<CreatedS3Key | null>(null);
  const [projectName, setProjectName] = useState('my-app');
  const [folderMsg, setFolderMsg] = useState('');
  const [guideTab, setGuideTab] = useState<GuideTab>('nextjs');
  const [copiedId, setCopiedId] = useState('');
  const [err, setErr] = useState('');

  const load = async () => {
    try {
      const [st, kl, dl] = await Promise.all([api.s3Status(), api.s3ListKeys(), api.listDrives()]);
      setStatus(st);
      setKeys(kl.keys || []);
      setDrives(dl.drives || []);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const handleToggle = async () => {
    if (!status) return;
    setErr('');
    try {
      const next = await api.s3Toggle(!status.running);
      setStatus(next);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const handleCreateKey = async () => {
    setErr('');
    try {
      const res = await api.s3CreateKey(label || 'app-key');
      setCreatedKey(res.key);
      setLabel('');
      await load();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const copyText = (id: string, text: string) => {
    void navigator.clipboard?.writeText(text);
    setCopiedId(id);
    setTimeout(() => setCopiedId((prev) => (prev === id ? '' : prev)), 2000);
  };

  const endpoint = status?.endpoint || 'http://127.0.0.1:9000';
  const region = status?.region || 'us-east-1';
  const bucket = drives[0]?.name || 'my-bucket';
  const cleanProject = projectName.trim().replace(/^\/+|\/+$/g, '') || 'my-app';
  const s3Prefix = `storage/buckets/${cleanProject}`;
  const filesFolderUrl = `/files/${s3Prefix.split('/').map(encodeURIComponent).join('/')}`;
  const accessSample = createdKey?.accessKeyId || keys.find((k) => !k.revokedAt)?.accessKeyId || '<ACCESS_KEY_ID>';
  const secretSample = createdKey?.secretAccessKey || '<SECRET_ACCESS_KEY>';

  const handleCreateProjectFolder = async () => {
    const targetDrive = drives[0];
    if (!targetDrive) return;
    setErr('');
    setFolderMsg('');
    try {
      await api.createFolder(targetDrive.id, s3Prefix);
      setFolderMsg(`Created folder /${s3Prefix} in your drive.`);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const envSnippet = `S3_ENDPOINT=${endpoint}
S3_REGION=${region}
S3_BUCKET=${bucket}
S3_PREFIX=${s3Prefix}
S3_ACCESS_KEY_ID=${accessSample}
S3_SECRET_ACCESS_KEY=${secretSample}`;

  const nextjsInstall = `npm install @aws-sdk/client-s3`;
  const nextjsCode = `// lib/s3.ts (Next.js / Node.js)
import { S3Client, PutObjectCommand, GetObjectCommand, ListObjectsV2Command } from "@aws-sdk/client-s3";

const BUCKET = process.env.S3_BUCKET || "${bucket}";
const PREFIX = (process.env.S3_PREFIX || "${s3Prefix}").replace(/^\\/+|\\/+$/g, "");
const withPrefix = (key: string) => (PREFIX ? \`\${PREFIX}/\${key.replace(/^\\/+/, "")}\` : key);

export const s3 = new S3Client({
  region: process.env.S3_REGION || "${region}",
  endpoint: process.env.S3_ENDPOINT || "${endpoint}",
  forcePathStyle: true,
  credentials: {
    accessKeyId: process.env.S3_ACCESS_KEY_ID!,
    secretAccessKey: process.env.S3_SECRET_ACCESS_KEY!,
  },
});

export async function uploadFile(key: string, body: Buffer | Uint8Array, contentType: string) {
  await s3.send(new PutObjectCommand({
    Bucket: BUCKET,
    Key: withPrefix(key),
    Body: body,
    ContentType: contentType,
  }));
}

export async function listFiles(subPrefix = "") {
  const res = await s3.send(new ListObjectsV2Command({
    Bucket: BUCKET,
    Prefix: withPrefix(subPrefix),
  }));
  return res.Contents ?? [];
}

export async function downloadFile(key: string) {
  const res = await s3.send(new GetObjectCommand({
    Bucket: BUCKET,
    Key: withPrefix(key),
  }));
  return res.Body;
}`;

  const goInstall = `go get github.com/aws/aws-sdk-go-v2/config github.com/aws/aws-sdk-go-v2/credentials github.com/aws/aws-sdk-go-v2/service/s3`;
  const goCode = `// storage/s3.go (Go / Gin)
package storage

import (
	"context"
	"io"
	"os"
	"path"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func NewTeleDriveS3(ctx context.Context) (*s3.Client, error) {
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion("${region}"),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			os.Getenv("S3_ACCESS_KEY_ID"),
			os.Getenv("S3_SECRET_ACCESS_KEY"),
			"",
		)),
	)
	if err != nil {
		return nil, err
	}
	return s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String("${endpoint}")
		o.UsePathStyle = true
	}), nil
}

func Upload(ctx context.Context, client *s3.Client, key string, body io.Reader) error {
	fullKey := path.Join("${s3Prefix}", key)
	_, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String("${bucket}"),
		Key:    aws.String(fullKey),
		Body:   body,
	})
	return err
}`;

  const pythonInstall = `pip install boto3`;
  const pythonCode = `# storage.py (Python / FastAPI)
import os
import boto3
from botocore.config import Config

BUCKET = os.getenv("S3_BUCKET", "${bucket}")
PREFIX = os.getenv("S3_PREFIX", "${s3Prefix}").strip("/")

s3 = boto3.client(
    "s3",
    endpoint_url=os.getenv("S3_ENDPOINT", "${endpoint}"),
    region_name=os.getenv("S3_REGION", "${region}"),
    aws_access_key_id=os.getenv("S3_ACCESS_KEY_ID"),
    aws_secret_access_key=os.getenv("S3_SECRET_ACCESS_KEY"),
    config=Config(s3={"addressing_style": "path"}),
)

# Upload into ${s3Prefix}/local.png (visible at /files/${s3Prefix})
s3.upload_file("local.png", BUCKET, f"{PREFIX}/local.png")

# List project files
print(s3.list_objects_v2(Bucket=BUCKET, Prefix=f"{PREFIX}/").get("Contents", []))`;

  const laravelInstall = `composer require league/flysystem-aws-s3-v3 "^3.0"`;
  const laravelCode = `# .env (Laravel)
FILESYSTEM_DISK=s3
AWS_ACCESS_KEY_ID=${accessSample}
AWS_SECRET_ACCESS_KEY=${secretSample}
AWS_DEFAULT_REGION=${region}
AWS_BUCKET=${bucket}
AWS_ENDPOINT=${endpoint}
AWS_USE_PATH_STYLE_ENDPOINT=true

// In config/filesystems.php -> 'disks' -> 's3':
// 'root' => '${s3Prefix}',
//
// Then all Storage::disk('s3')->put('hello.txt', 'Hi') files appear in /files/${s3Prefix}!`;

  const awsCliSnippet = `aws configure set aws_access_key_id ${accessSample} --profile teledrive
aws configure set aws_secret_access_key ${secretSample} --profile teledrive
aws configure set region ${region} --profile teledrive
aws --profile teledrive --endpoint-url ${endpoint} s3 cp ./file.txt s3://${bucket}/${s3Prefix}/file.txt
aws --profile teledrive --endpoint-url ${endpoint} s3 ls s3://${bucket}/${s3Prefix}/`;

  const rcloneSnippet = `# ~/.config/rclone/rclone.conf
[teledrive]
type = s3
provider = Other
access_key_id = ${accessSample}
secret_access_key = ${secretSample}
endpoint = ${endpoint}
region = ${region}
force_path_style = true

# Sync directly into /files/${s3Prefix}:
# rclone copy ./folder teledrive:${bucket}/${s3Prefix}/folder`;

  const guides: Record<GuideTab, { label: string; install?: string; code: string }> = {
    nextjs: { label: 'Next.js / Node.js', install: nextjsInstall, code: nextjsCode },
    go: { label: 'Go / Gin', install: goInstall, code: goCode },
    python: { label: 'Python / FastAPI', install: pythonInstall, code: pythonCode },
    laravel: { label: 'Laravel / PHP', install: laravelInstall, code: laravelCode },
    awscli: { label: 'AWS CLI', code: awsCliSnippet },
    rclone: { label: 'rclone', code: rcloneSnippet },
  };

  const activeGuide = guides[guideTab];

  const aiAgentPrompt = `Integrate my local TeleDrive S3-compatible storage gateway into this project (${activeGuide.label}).

Connection details:
- S3 Endpoint: ${endpoint}
- Region: ${region}
- Bucket: ${bucket}
- Key Prefix (Folder): ${s3Prefix}/ (all uploaded keys MUST be prefixed with "${s3Prefix}/" so files appear in TeleDrive at http://127.0.0.1:8765${filesFolderUrl})
- Addressing style: Path-style REQUIRED (forcePathStyle: true / UsePathStyle: true / addressing_style: path)
- Auth: AWS Signature Version 4 (SigV4)
- Environment variables to read (do NOT hardcode secrets; add them to .env / .env.local and ensure .env is in .gitignore):
  S3_ENDPOINT=${endpoint}
  S3_REGION=${region}
  S3_BUCKET=${bucket}
  S3_PREFIX=${s3Prefix}
  S3_ACCESS_KEY_ID=${accessSample}
  S3_SECRET_ACCESS_KEY=<paste secret from TeleDrive>

Tasks:
1. Install the official AWS S3 SDK for this project${activeGuide.install ? ` (${activeGuide.install})` : ''}.
2. Create a reusable S3 storage client configured with the endpoint above, path-style addressing, and automatic "${s3Prefix}/" key prefixing.
3. Implement helper functions/endpoints for upload (PutObject), download/stream (GetObject with Range support), list (ListObjectsV2 scoped to "${s3Prefix}/"), and delete (DeleteObject).
4. Add a quick verification test or script that uploads a small test file to "${s3Prefix}/test.txt" in bucket "${bucket}", lists it, downloads it back, and verifies the bytes match.`;

  return (
    <div className="page-full">
      {err && <div className="error-box">{err}</div>}

      {/* Gateway Status Bar */}
      <section className="panel" style={{ padding: '12px 16px' }}>
        <div className="row" style={{ justifyContent: 'space-between' }}>
          <div className="row" style={{ gap: 10 }}>
            <h2 className="panel-title">S3-compatible gateway</h2>
            <span className={`badge ${status?.running ? 'ok' : ''}`}>
              <span className={`status-dot ${status?.running ? 'ok' : ''}`} />
              {status?.running ? 'Running' : 'Stopped'}
            </span>
            <span className="muted">
              <code>{endpoint}</code> · <code>{region}</code> · bucket <code>{bucket}</code>
            </span>
          </div>
          <button
            type="button"
            className={status?.running ? 'secondary' : ''}
            onClick={() => void handleToggle()}
          >
            {status?.running ? 'Stop gateway' : 'Start gateway'}
          </button>
        </div>
      </section>

      {/* Full-Width 2-Column Split: Keys & Env (Left) + SDK & Agent Prompt (Right) */}
      <div className="split-2">
        <div className="col" style={{ gap: 12 }}>
          {/* Access Keys */}
          <section className="panel col" style={{ gap: 12 }}>
            <div>
              <h2 className="panel-title">Access keys</h2>
              <p className="panel-subtitle">Secret keys are stored locally in your OS Keyring.</p>
            </div>

            <div className="row">
              <input
                type="text"
                placeholder="Key label (e.g. nextjs-app)"
                value={label}
                onChange={(e) => setLabel(e.target.value)}
                style={{ flex: 1, minWidth: 180 }}
              />
              <button type="button" onClick={() => void handleCreateKey()}>
                Create key
              </button>
            </div>

            {createdKey && (
              <div className="warning col" style={{ gap: 6 }}>
                <div className="row" style={{ justifyContent: 'space-between' }}>
                  <strong>Save your secret now — shown once.</strong>
                  <button type="button" className="secondary" onClick={() => copyText('env-new', envSnippet)}>
                    {copiedId === 'env-new' ? <IconCheck size={13} /> : <IconCopy size={13} />}
                    {copiedId === 'env-new' ? 'Copied' : 'Copy .env'}
                  </button>
                </div>
                <div className="mono" style={{ fontSize: 12 }}>
                  ID: <code>{createdKey.accessKeyId}</code>
                </div>
                <div className="mono" style={{ fontSize: 12 }}>
                  Secret: <code>{createdKey.secretAccessKey}</code>
                </div>
              </div>
            )}

            <div className="data-table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>Access Key ID</th>
                    <th>Label</th>
                    <th>Status</th>
                    <th style={{ width: 90 }}>Action</th>
                  </tr>
                </thead>
                <tbody>
                  {keys.length === 0 ? (
                    <tr>
                      <td colSpan={4} className="muted">
                        No S3 keys yet. Create one above to connect your projects.
                      </td>
                    </tr>
                  ) : (
                    keys.map((k) => (
                      <tr key={k.accessKeyId}>
                        <td>
                          <code>{k.accessKeyId}</code>
                        </td>
                        <td>{k.label || '—'}</td>
                        <td>
                          <span className={`badge ${k.revokedAt ? 'warn' : 'ok'}`}>
                            {k.revokedAt ? 'Revoked' : 'Active'}
                          </span>
                        </td>
                        <td>
                          {!k.revokedAt && (
                            <button
                              type="button"
                              className="danger-ghost"
                              onClick={() => void api.s3RevokeKey(k.accessKeyId).then(load)}
                            >
                              Revoke
                            </button>
                          )}
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </section>

          {/* Project Prefix & .env */}
          <section className="panel col" style={{ gap: 12 }}>
            <div className="row" style={{ justifyContent: 'space-between' }}>
              <div>
                <h2 className="panel-title">Project folder &amp; .env</h2>
                <p className="panel-subtitle">Isolate each app under its own prefix in My Files.</p>
              </div>
              <button type="button" className="secondary" onClick={() => copyText('env', envSnippet)}>
                {copiedId === 'env' ? <IconCheck size={13} /> : <IconCopy size={13} />}
                {copiedId === 'env' ? 'Copied' : 'Copy .env'}
              </button>
            </div>

            <div className="row">
              <span className="muted mono">storage/buckets/</span>
              <input
                type="text"
                placeholder="my-app"
                value={projectName}
                onChange={(e) => setProjectName(e.target.value)}
                style={{ width: 160 }}
              />
              <button type="button" className="secondary" onClick={() => void handleCreateProjectFolder()}>
                <IconFolderPlus size={14} />
                Create
              </button>
              <Link className="btn ghost" to={filesFolderUrl}>
                Open folder
              </Link>
            </div>

            {folderMsg && <div className="notice">{folderMsg}</div>}
            <pre>{envSnippet}</pre>
          </section>
        </div>

        <div className="col" style={{ gap: 12 }}>
          {/* SDK Examples */}
          <section className="panel col" style={{ gap: 12 }}>
            <h2 className="panel-title">SDK integration</h2>
            <div className="tab-strip" role="tablist">
              {(Object.keys(guides) as GuideTab[]).map((id) => (
                <button
                  key={id}
                  type="button"
                  role="tab"
                  aria-selected={guideTab === id}
                  className={`tab-btn ${guideTab === id ? 'active' : ''}`}
                  onClick={() => setGuideTab(id)}
                >
                  {guides[id].label}
                </button>
              ))}
            </div>

            {activeGuide.install && (
              <div className="col" style={{ gap: 6 }}>
                <div className="row" style={{ justifyContent: 'space-between' }}>
                  <strong style={{ fontSize: 12.5 }}>Install</strong>
                  <button
                    type="button"
                    className="secondary"
                    style={{ padding: '4px 8px', fontSize: 12 }}
                    onClick={() => copyText('install-' + guideTab, activeGuide.install!)}
                  >
                    {copiedId === 'install-' + guideTab ? <IconCheck size={12} /> : <IconCopy size={12} />}
                    {copiedId === 'install-' + guideTab ? 'Copied' : 'Copy'}
                  </button>
                </div>
                <pre>{activeGuide.install}</pre>
              </div>
            )}

            <div className="col" style={{ gap: 6 }}>
              <div className="row" style={{ justifyContent: 'space-between' }}>
                <strong style={{ fontSize: 12.5 }}>{activeGuide.label}</strong>
                <button
                  type="button"
                  className="secondary"
                  style={{ padding: '4px 8px', fontSize: 12 }}
                  onClick={() => copyText('code-' + guideTab, activeGuide.code)}
                >
                  {copiedId === 'code-' + guideTab ? <IconCheck size={12} /> : <IconCopy size={12} />}
                  {copiedId === 'code-' + guideTab ? 'Copied' : 'Copy code'}
                </button>
              </div>
              <pre>{activeGuide.code}</pre>
            </div>
          </section>

          {/* AI Agent Prompt */}
          <section className="panel col" style={{ gap: 10 }}>
            <div className="row" style={{ justifyContent: 'space-between' }}>
              <div>
                <h2 className="panel-title">Prompt for coding agents</h2>
                <p className="panel-subtitle">Paste into Cursor, Claude Code, Codex, or Antigravity.</p>
              </div>
              <button type="button" onClick={() => copyText('ai-prompt', aiAgentPrompt)}>
                {copiedId === 'ai-prompt' ? <IconCheck size={13} /> : <IconSparkles size={13} />}
                {copiedId === 'ai-prompt' ? 'Copied' : 'Copy prompt'}
              </button>
            </div>
            <pre style={{ whiteSpace: 'pre-wrap', maxHeight: 240, overflowY: 'auto' }}>{aiAgentPrompt}</pre>
          </section>
        </div>
      </div>
    </div>
  );
};
