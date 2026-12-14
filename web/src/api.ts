export interface AuthStatus {
  authenticated: boolean;
  csrfToken?: string;
  os: string;
  stopGuide: string;
  sessionNotice: string;
  telegram: {
    stage: string;
    qr?: string;
    error?: string;
    channelId?: string;
    channelTitle?: string;
    isPremium: boolean;
    maxFileSizeBytes: number;
  };
}

export interface Channel {
  id: string;
  title: string;
  isPrivate: boolean;
}

export interface Drive {
  id: string;
  name: string;
  channelId: string;
  encrypted: boolean;
  unlocked: boolean;
  maxFileSize: number;
  chunkSize: number;
  createdAt: string;
}

export interface FileEntry {
  id: string;
  driveId: string;
  parentPath: string;
  name: string;
  fullPath: string;
  isFolder: boolean;
  size: number;
  hash: string;
  mimeType: string;
  currentVersionId?: string;
  trashed: boolean;
  trashedAt?: string;
  createdAt: string;
  updatedAt: string;
}

export interface FileVersion {
  id: string;
  fileId: string;
  driveId: string;
  versionNum: number;
  size: number;
  hash: string;
  encrypted: boolean;
  remoteManifestKey: string;
  createdAt: string;
}

export interface Transfer {
  id: string;
  kind: string;
  driveId: string;
  filePath: string;
  status: string;
  bytesDone: number;
  bytesTotal: number;
  error?: string;
  updatedAt: string;
}

export interface BackupFolder {
  id: string;
  driveId: string;
  localPath: string;
  remotePrefix: string;
  syncMode: 'bidirectional' | 'backup';
  scheduleIntervalSec: number;
  exclusions: string[];
  enabled: boolean;
  lastSyncAt?: string;
  createdAt: string;
}

export interface BackupSyncResult {
  folderId: string;
  uploaded: number;
  downloaded: number;
  deleted: number;
  conflicts: number;
  skipped: number;
  errors: number;
}

export interface S3Status {
  enabled: boolean;
  running: boolean;
  endpoint: string;
  region: string;
}

export interface S3Key {
  accessKeyId: string;
  label: string;
  createdAt: string;
  revokedAt?: string;
}

export interface CreatedS3Key extends S3Key {
  secretAccessKey: string;
}

export interface EnvSettings {
  port: number;
  s3Port: number;
  dbType: string;
  databaseUrl: string;
  dbHost: string;
  dbPort: string;
  dbUser: string;
  dbPassword: string;
  dbName: string;
  dbSslMode: string;
}

export interface EnvConfigState {
  path: string;
  exists: boolean;
  raw: string;
  settings: EnvSettings;
  restartRequired: boolean;
}

export interface DetectedCLI {
  id: string;
  name: string;
  binaryPath?: string;
  available: boolean;
}

export interface TelegramChatGroup {
  id: string;
  title: string;
  kind: 'group' | 'supergroup' | 'channel';
  username?: string;
}

export interface AgentAccessGroup {
  id: string;
  driveId: string;
  name: string;
  sourceType: 'telegram_group' | 'drive';
  telegramGroupId?: string;
  telegramGroupTitle?: string;
  prefixes: string[];
  fileFilter: 'all' | 'images' | 'docs';
  maxFiles: number;
  createdAt: string;
}

export interface AgentChatMessage {
  id: string;
  groupId: string;
  agentCli: string;
  role: 'user' | 'assistant';
  content: string;
  stagedFiles?: string[];
  createdAt: string;
}

export interface AgentChatResult {
  userMessage: AgentChatMessage;
  assistantMessage: AgentChatMessage;
  stagedFiles: string[];
}

let csrfTokenMem = '';

export function setCsrfToken(tok?: string) {
  if (tok) csrfTokenMem = tok;
}

function getCsrfFromCookie(): string {
  const match = document.cookie.match(/(?:^|; )teledrive_csrf=([^;]+)/);
  return match ? decodeURIComponent(match[1]) : csrfTokenMem;
}

async function request<T>(url: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  const method = (init.method || 'GET').toUpperCase();
  if (method !== 'GET' && method !== 'HEAD') {
    const csrf = getCsrfFromCookie();
    if (csrf) headers.set('X-CSRF-Token', csrf);
    if (!(init.body instanceof FormData) && !headers.has('Content-Type') && init.body) {
      headers.set('Content-Type', 'application/json');
    }
  }
  const res = await fetch(url, { ...init, headers, credentials: 'same-origin' });
  const text = await res.text();
  const data = text ? JSON.parse(text) : {};
  if (!res.ok) {
    throw new Error(data.error || `Request failed (${res.status})`);
  }
  return data as T;
}

export const api = {
  authStatus: () => request<AuthStatus>('/api/auth/status'),
  bootstrap: (token: string) =>
    request<AuthStatus>('/api/auth/bootstrap?redirect=0', {
      method: 'POST',
      body: JSON.stringify({ token }),
    }),
  connect: (apiId: number, apiHash: string) =>
    request<AuthStatus>('/api/auth/connect', {
      method: 'POST',
      body: JSON.stringify({ apiId, apiHash }),
    }),
  loginPhone: (phone: string) =>
    request<AuthStatus>('/api/auth/login/phone', {
      method: 'POST',
      body: JSON.stringify({ phone }),
    }),
  loginCode: (code: string) =>
    request<AuthStatus>('/api/auth/login/code', {
      method: 'POST',
      body: JSON.stringify({ code }),
    }),
  loginPassword: (password: string) =>
    request<AuthStatus>('/api/auth/login/password', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),
  loginQR: () => request<AuthStatus>('/api/auth/login/qr', { method: 'POST' }),
  listChannels: () => request<{ channels: Channel[] }>('/api/auth/channels'),
  createChannel: (title: string) =>
    request<{ channel: Channel; drive: Drive }>('/api/auth/channels/create', {
      method: 'POST',
      body: JSON.stringify({ title }),
    }),
  selectChannel: (channelId: string) =>
    request<{ channel: Channel; drive: Drive }>('/api/auth/channels/select', {
      method: 'POST',
      body: JSON.stringify({ channelId }),
    }),
  disconnect: () =>
    request<{ disconnected: boolean; revocationErr?: string; manualSteps?: string; status: AuthStatus }>(
      '/api/auth/disconnect',
      { method: 'POST' }
    ),

  listDrives: () => request<{ drives: Drive[] }>('/api/drives'),
  createDrive: (name: string) =>
    request<{ drive: Drive }>('/api/drives', { method: 'POST', body: JSON.stringify({ name }) }),
  enableEncryption: (driveId: string, passphrase: string) =>
    request<{ drive: Drive }>(`/api/drives/${encodeURIComponent(driveId)}/encryption/enable`, {
      method: 'POST',
      body: JSON.stringify({ passphrase }),
    }),
  recoverEncryption: (driveId: string, passphrase: string) =>
    request<{ drive: Drive }>(`/api/drives/${encodeURIComponent(driveId)}/encryption/recover`, {
      method: 'POST',
      body: JSON.stringify({ passphrase }),
    }),
  rebuildDrive: (driveId: string) =>
    request<{ rebuiltVersions: number }>(`/api/drives/${encodeURIComponent(driveId)}/rebuild`, {
      method: 'POST',
    }),

  listFiles: (driveId: string, path = '', trashed = false, q = '') => {
    const params = new URLSearchParams();
    if (path) params.set('path', path);
    if (trashed) params.set('trashed', 'true');
    if (q) params.set('q', q);
    return request<{ files: FileEntry[] }>(`/api/drives/${encodeURIComponent(driveId)}/files?${params}`);
  },
  createFolder: (driveId: string, path: string) =>
    request<{ file: FileEntry }>(`/api/drives/${encodeURIComponent(driveId)}/folders`, {
      method: 'POST',
      body: JSON.stringify({ path }),
    }),
  uploadFile: (driveId: string, parentPath: string, file: File, relativePath?: string) => {
    const fd = new FormData();
    fd.append('parentPath', parentPath);
    if (relativePath) {
      fd.append('relativePath', relativePath);
    }
    fd.append('file', file);
    return request<{ file: FileEntry; version: FileVersion }>(
      `/api/drives/${encodeURIComponent(driveId)}/files/upload`,
      { method: 'POST', body: fd }
    );
  },
  listVersions: (driveId: string, fileId: string) =>
    request<{ versions: FileVersion[] }>(
      `/api/drives/${encodeURIComponent(driveId)}/files/${encodeURIComponent(fileId)}/versions`
    ),
  renameFile: (driveId: string, fileId: string, newPath: string) =>
    request<{ file: FileEntry }>(
      `/api/drives/${encodeURIComponent(driveId)}/files/${encodeURIComponent(fileId)}/rename`,
      { method: 'PATCH', body: JSON.stringify({ newPath }) }
    ),
  trashFile: (driveId: string, fileId: string) =>
    request<{ file: FileEntry }>(
      `/api/drives/${encodeURIComponent(driveId)}/files/${encodeURIComponent(fileId)}/trash`,
      { method: 'POST' }
    ),
  restoreFile: (driveId: string, fileId: string) =>
    request<{ file: FileEntry }>(
      `/api/drives/${encodeURIComponent(driveId)}/files/${encodeURIComponent(fileId)}/restore`,
      { method: 'POST' }
    ),
  permanentDeleteFile: (driveId: string, fileId: string) =>
    request<{ deleted: boolean }>(
      `/api/drives/${encodeURIComponent(driveId)}/files/${encodeURIComponent(fileId)}`,
      { method: 'DELETE' }
    ),
  downloadUrl: (driveId: string, fileId: string, versionId?: string, inline = false) => {
    const base = `/api/drives/${encodeURIComponent(driveId)}/files/${encodeURIComponent(fileId)}/download`;
    const params = new URLSearchParams();
    if (versionId) params.set('versionId', versionId);
    if (inline) params.set('inline', '1');
    const qs = params.toString();
    return qs ? `${base}?${qs}` : base;
  },
  folderDownloadUrl: (driveId: string, folderPath: string) => {
    const params = new URLSearchParams();
    if (folderPath) params.set('path', folderPath);
    const qs = params.toString();
    const base = `/api/drives/${encodeURIComponent(driveId)}/folders/download`;
    return qs ? `${base}?${qs}` : base;
  },
  downloadSelectedZip: async (driveId: string, fileIds: string[]): Promise<{ blob: Blob; filename: string }> => {
    const headers = new Headers({ 'Content-Type': 'application/json' });
    const csrf = getCsrfFromCookie();
    if (csrf) headers.set('X-CSRF-Token', csrf);
    const res = await fetch(`/api/drives/${encodeURIComponent(driveId)}/files/download-zip`, {
      method: 'POST',
      headers,
      credentials: 'same-origin',
      body: JSON.stringify({ fileIds }),
    });
    if (!res.ok) {
      const errJson = await res.json().catch(() => ({}));
      throw new Error(errJson.error || `Zip download failed (${res.status})`);
    }
    const disp = res.headers.get('Content-Disposition') || '';
    const m = disp.match(/filename="([^"]+)"/);
    return {
      blob: await res.blob(),
      filename: m ? m[1] : 'teledrive-selected.zip',
    };
  },

  listBackupFolders: () => request<{ folders: BackupFolder[] }>('/api/backups/folders'),
  updateBackupFolder: (
    id: string,
    scheduleIntervalSec: number,
    exclusions: string[],
    enabled: boolean,
    syncMode: 'bidirectional' | 'backup' = 'bidirectional',
    remotePrefix = ''
  ) =>
    request<{ folder: BackupFolder }>(`/api/backups/folders/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ scheduleIntervalSec, exclusions, enabled, syncMode, remotePrefix }),
    }),
  deleteBackupFolder: (id: string) =>
    request<{ deleted: boolean }>(`/api/backups/folders/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  syncBackupFolder: (id: string) =>
    request<{ result: BackupSyncResult }>(
      `/api/backups/folders/${encodeURIComponent(id)}/sync`,
      { method: 'POST' }
    ),
  restoreVersionToFolder: (folderId: string, versionId: string, destination: string) =>
    request<{ restoredPath: string }>('/api/backups/restore', {
      method: 'POST',
      body: JSON.stringify({ folderId, versionId, destination }),
    }),

  s3Status: () => request<S3Status>('/api/s3/status'),
  s3Toggle: (enabled: boolean) =>
    request<S3Status>('/api/s3/toggle', { method: 'POST', body: JSON.stringify({ enabled }) }),
  s3ListKeys: () => request<{ keys: S3Key[] }>('/api/s3/keys'),
  s3CreateKey: (label: string) =>
    request<{ key: CreatedS3Key }>('/api/s3/keys', { method: 'POST', body: JSON.stringify({ label }) }),
  s3RevokeKey: (id: string) =>
    request<{ revoked: boolean }>(`/api/s3/keys/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  getEnvConfig: () => request<EnvConfigState>('/api/settings/env'),
  saveEnvStructured: (settings: EnvSettings) =>
    request<EnvConfigState>('/api/settings/env', {
      method: 'PUT',
      body: JSON.stringify({ mode: 'structured', settings }),
    }),
  saveEnvRaw: (raw: string) =>
    request<EnvConfigState>('/api/settings/env', {
      method: 'PUT',
      body: JSON.stringify({ mode: 'raw', raw }),
    }),

  listAgentCLIs: () => request<{ clis: DetectedCLI[] }>('/api/agents/clis'),
  listTelegramGroups: () => request<{ groups: TelegramChatGroup[] }>('/api/agents/telegram-groups'),
  listAgentGroups: (driveId?: string) =>
    request<{ groups: AgentAccessGroup[] }>(
      driveId ? `/api/agents/groups?driveId=${encodeURIComponent(driveId)}` : '/api/agents/groups'
    ),
  createAgentGroup: (payload: {
    driveId: string;
    name: string;
    sourceType: 'telegram_group' | 'drive';
    telegramGroupId?: string;
    telegramGroupTitle?: string;
    prefixes?: string[];
    fileFilter: 'all' | 'images' | 'docs';
    maxFiles: number;
  }) =>
    request<{ group: AgentAccessGroup }>('/api/agents/groups', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deleteAgentGroup: (id: string) =>
    request<{ deleted: boolean }>(`/api/agents/groups/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listAgentMessages: (groupId: string) =>
    request<{ messages: AgentChatMessage[] }>(`/api/agents/groups/${encodeURIComponent(groupId)}/messages`),
  clearAgentMessages: (groupId: string) =>
    request<{ cleared: boolean }>(`/api/agents/groups/${encodeURIComponent(groupId)}/messages`, {
      method: 'DELETE',
    }),
  sendAgentPrompt: (groupId: string, agentCli: string, prompt: string) =>
    request<AgentChatResult>(`/api/agents/groups/${encodeURIComponent(groupId)}/chat`, {
      method: 'POST',
      body: JSON.stringify({ agentCli, prompt }),
    }),
};

export function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  return `${(bytes / Math.pow(1024, i)).toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}
