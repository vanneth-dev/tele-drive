import React, { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { api, CreatedS3Key, Drive, S3Key, S3Status } from '../api';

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
    <div>
      {err && <div className="error-box">{err}</div>}

      <div className="card">
        <div className="row" style={{ justifyContent: 'space-between' }}>
          <div>
            <h2>S3-Compatible Gateway</h2>
            <p className="muted" style={{ margin: 0 }}>
              Endpoint: <code>{endpoint}</code> • Region: <code>{region}</code> • Bucket: <code>{bucket}</code> (path-style, AWS SigV4)
            </p>
          </div>
          <div className="row">
            <span className={`badge ${status?.running ? 'ok' : ''}`}>
              {status?.running ? 'Running' : 'Stopped'}
            </span>
            <button onClick={() => void handleToggle()}>
              {status?.running ? 'Disable S3 Gateway' : 'Enable S3 Gateway'}
            </button>
          </div>
        </div>
      </div>

      <div className="card">
        <h3>1. Create Access Key (Secrets stored in OS Keyring)</h3>
        <div className="row" style={{ marginBottom: 12 }}>
          <input
            type="text"
            placeholder="Key label (e.g. nextjs-app, gin-api)"
            value={label}
            onChange={(e) => setLabel(e.target.value)}
            style={{ minWidth: 240 }}
          />
          <button onClick={() => void handleCreateKey()}>Create Access Key</button>
        </div>

        {createdKey && (
          <div className="warning">
            <div className="row" style={{ justifyContent: 'space-between', marginBottom: 6 }}>
              <strong>Save your Secret Access Key now — it is auto-filled in the snippets below and will not be shown again:</strong>
              <button className="secondary" onClick={() => copyText('env-new', envSnippet)}>
                {copiedId === 'env-new' ? '✓ Copied .env' : 'Copy .env'}
              </button>
            </div>
            <div>Access Key ID: <code>{createdKey.accessKeyId}</code></div>
            <div>Secret Access Key: <code>{createdKey.secretAccessKey}</code></div>
          </div>
        )}

        <table>
          <thead>
            <tr>
              <th>Access Key ID</th>
              <th>Label</th>
              <th>Status</th>
              <th>Action</th>
            </tr>
          </thead>
          <tbody>
            {keys.length === 0 ? (
              <tr>
                <td colSpan={4} className="muted">
                  No S3 keys created yet. Create one above to connect your projects.
                </td>
              </tr>
            ) : (
              keys.map((k) => (
                <tr key={k.accessKeyId}>
                  <td><code>{k.accessKeyId}</code></td>
                  <td>{k.label || '-'}</td>
                  <td>
                    <span className={`badge ${k.revokedAt ? 'warn' : 'ok'}`}>
                      {k.revokedAt ? 'Revoked' : 'Active'}
                    </span>
                  </td>
                  <td>
                    {!k.revokedAt && (
                      <button className="danger" onClick={() => void api.s3RevokeKey(k.accessKeyId).then(load)}>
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

      <div className="card col">
        <div className="row" style={{ justifyContent: 'space-between' }}>
          <h3 style={{ margin: 0 }}>2. Project Folder &amp; SDK Integration</h3>
          <button className="secondary" onClick={() => copyText('env', envSnippet)}>
            {copiedId === 'env' ? '✓ Copied .env' : 'Copy .env Variables'}
          </button>
        </div>

        <p className="muted" style={{ margin: 0 }}>
          By default S3 keys store at the root of <code>/files</code>. Use a bucket folder like <code>storage/buckets/my-app</code> so each app stores files cleanly in its own folder:
        </p>

        <div className="row">
          <span className="muted">storage / buckets /</span>
          <input
            type="text"
            placeholder="my-app"
            value={projectName}
            onChange={(e) => setProjectName(e.target.value)}
            style={{ width: 200 }}
          />
          <button className="secondary" onClick={() => void handleCreateProjectFolder()}>
            Create Folder
          </button>
          <Link className="action-link" to={filesFolderUrl}>
            Open {filesFolderUrl} →
          </Link>
        </div>
        {folderMsg && <div className="notice" style={{ marginBottom: 0 }}>{folderMsg}</div>}

        <pre style={{ margin: 0 }}>{envSnippet}</pre>

        <div className="row" style={{ gap: 6, marginTop: 6 }}>
          {(Object.keys(guides) as GuideTab[]).map((id) => (
            <button
              key={id}
              className={guideTab === id ? '' : 'secondary'}
              onClick={() => setGuideTab(id)}
            >
              {guides[id].label}
            </button>
          ))}
        </div>

        {activeGuide.install && (
          <div>
            <div className="row" style={{ justifyContent: 'space-between', marginBottom: 6 }}>
              <strong style={{ fontSize: '0.86rem' }}>Install SDK</strong>
              <button className="secondary" onClick={() => copyText('install-' + guideTab, activeGuide.install!)}>
                {copiedId === 'install-' + guideTab ? '✓ Copied' : 'Copy Install'}
              </button>
            </div>
            <pre style={{ margin: 0 }}>{activeGuide.install}</pre>
          </div>
        )}

        <div>
          <div className="row" style={{ justifyContent: 'space-between', marginBottom: 6 }}>
            <strong style={{ fontSize: '0.86rem' }}>{activeGuide.label} Example</strong>
            <button className="secondary" onClick={() => copyText('code-' + guideTab, activeGuide.code)}>
              {copiedId === 'code-' + guideTab ? '✓ Copied' : 'Copy Code'}
            </button>
          </div>
          <pre style={{ margin: 0 }}>{activeGuide.code}</pre>
        </div>
      </div>

      <div className="card col">
        <div className="row" style={{ justifyContent: 'space-between' }}>
          <div>
            <h3 style={{ margin: '0 0 4px' }}>3. Copy Prompt for AI Agents</h3>
            <p className="muted" style={{ margin: 0 }}>
              Paste this into Antigravity, Cursor, Claude Code, or Codex in your other project to integrate TeleDrive S3 automatically. (Secret key is left as a placeholder for safety.)
            </p>
          </div>
          <button onClick={() => copyText('ai-prompt', aiAgentPrompt)}>
            {copiedId === 'ai-prompt' ? '✓ Copied AI Prompt' : '✨ Copy AI Agent Prompt'}
          </button>
        </div>
        <pre style={{ margin: 0, whiteSpace: 'pre-wrap' }}>{aiAgentPrompt}</pre>
      </div>
    </div>
  );
};
