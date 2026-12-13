import React, { useCallback, useEffect, useRef, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { api, BackupFolder, Drive, FileEntry, FileVersion, formatBytes } from '../api';

interface Props {
  activeDrive: Drive | null;
  showTrash: boolean;
  uploadTriggerRef: React.MutableRefObject<(() => void) | null>;
  onNotify: (kind: 'ok' | 'err', text: string) => void;
  onRefreshDrives: () => Promise<void>;
}

function fileIcon(entry: FileEntry): string {
  if (entry.isFolder) return '📁';
  const name = entry.name.toLowerCase();
  if (/\.(png|jpe?g|gif|webp|svg|heic)$/.test(name)) return '🖼️';
  if (/\.(mp4|mov|mkv|webm|avi)$/.test(name)) return '🎬';
  if (/\.(mp3|wav|flac|m4a|ogg)$/.test(name)) return '🎵';
  if (/\.(pdf|docx?|txt|md|rtf)$/.test(name)) return '📄';
  if (/\.(zip|tar|gz|7z|rar)$/.test(name)) return '📦';
  if (/\.(ts|tsx|js|go|py|rs|json|yml|yaml|html|css)$/.test(name)) return '💻';
  return '📎';
}

export const FileBrowser: React.FC<Props> = ({
  activeDrive,
  showTrash,
  uploadTriggerRef,
  onNotify,
  onRefreshDrives,
}) => {
  const { '*': pathSplat = '' } = useParams();
  const navigate = useNavigate();
  const currentPath = showTrash
    ? ''
    : pathSplat
        .split('/')
        .filter(Boolean)
        .map((s) => {
          try {
            return decodeURIComponent(s);
          } catch {
            return s;
          }
        })
        .join('/');

  const navigateToFolder = useCallback(
    (folderPath: string) => {
      const clean = folderPath.split('/').filter(Boolean).map(encodeURIComponent).join('/');
      navigate(clean ? `/files/${clean}` : '/files');
    },
    [navigate]
  );

  const [search, setSearch] = useState('');
  const [files, setFiles] = useState<FileEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [dragging, setDragging] = useState(false);
  const dragCounter = useRef(0);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const [selectedFile, setSelectedFile] = useState<FileEntry | null>(null);
  const [versions, setVersions] = useState<FileVersion[]>([]);
  const [backupFolders, setBackupFolders] = useState<BackupFolder[]>([]);
  const [restoreFolderId, setRestoreFolderId] = useState('');
  const [restoreDest, setRestoreDest] = useState('');

  const [folderModalOpen, setFolderModalOpen] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');
  const [renameTarget, setRenameTarget] = useState<FileEntry | null>(null);
  const [renameValue, setRenameValue] = useState('');
  const [recoverPass, setRecoverPass] = useState('');

  useEffect(() => {
    uploadTriggerRef.current = () => fileInputRef.current?.click();
    return () => {
      uploadTriggerRef.current = null;
    };
  }, [uploadTriggerRef]);

  useEffect(() => {
    setSelectedFile(null);
  }, [activeDrive?.id, showTrash, currentPath]);

  const loadFiles = useCallback(async () => {
    if (!activeDrive) return;
    setLoading(true);
    try {
      const res = await api.listFiles(activeDrive.id, currentPath, showTrash, search);
      setFiles(res.files || []);
    } catch (e) {
      onNotify('err', e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, [activeDrive, currentPath, showTrash, search, onNotify]);

  useEffect(() => {
    void loadFiles();
  }, [loadFiles]);

  useEffect(() => {
    api
      .listBackupFolders()
      .then((r) => {
        setBackupFolders(r.folders || []);
        if (r.folders?.length) setRestoreFolderId(r.folders[0].id);
      })
      .catch(() => {});
  }, []);

  const uploadFileList = useCallback(
    async (list: FileList | File[]) => {
      if (!activeDrive || !list.length) return;
      const items = Array.from(list);
      let okCount = 0;
      for (const file of items) {
        try {
          await api.uploadFile(activeDrive.id, currentPath, file);
          okCount++;
        } catch (ex) {
          onNotify('err', `Failed to upload ${file.name}: ${ex instanceof Error ? ex.message : String(ex)}`);
        }
      }
      if (okCount > 0) {
        onNotify('ok', `Uploaded ${okCount} file${okCount > 1 ? 's' : ''}`);
        await loadFiles();
      }
    },
    [activeDrive, currentPath, loadFiles, onNotify]
  );

  const handleDragEnter = (e: React.DragEvent) => {
    e.preventDefault();
    e.stopPropagation();
    if (showTrash) return;
    dragCounter.current += 1;
    if (e.dataTransfer.items && e.dataTransfer.items.length > 0) {
      setDragging(true);
    }
  };

  const handleDragLeave = (e: React.DragEvent) => {
    e.preventDefault();
    e.stopPropagation();
    dragCounter.current -= 1;
    if (dragCounter.current <= 0) {
      dragCounter.current = 0;
      setDragging(false);
    }
  };

  const handleDragOver = (e: React.DragEvent) => {
    e.preventDefault();
    e.stopPropagation();
  };

  const handleDrop = (e: React.DragEvent) => {
    e.preventDefault();
    e.stopPropagation();
    dragCounter.current = 0;
    setDragging(false);
    if (showTrash) return;
    if (e.dataTransfer.files && e.dataTransfer.files.length > 0) {
      void uploadFileList(e.dataTransfer.files);
      e.dataTransfer.clearData();
    }
  };

  const handleCreateFolder = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeDrive || !newFolderName.trim()) return;
    try {
      const full = currentPath ? `${currentPath}/${newFolderName.trim()}` : newFolderName.trim();
      await api.createFolder(activeDrive.id, full);
      setNewFolderName('');
      setFolderModalOpen(false);
      onNotify('ok', 'Folder created');
      await loadFiles();
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const handleRenameSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeDrive || !renameTarget || !renameValue.trim()) return;
    try {
      await api.renameFile(activeDrive.id, renameTarget.id, renameValue.trim());
      setRenameTarget(null);
      onNotify('ok', 'Renamed successfully');
      await loadFiles();
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const openVersions = async (f: FileEntry) => {
    if (!activeDrive) return;
    setSelectedFile(f);
    setRestoreDest(`restored-${f.name}`);
    try {
      const res = await api.listVersions(activeDrive.id, f.id);
      setVersions(res.versions || []);
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const handleRebuild = async () => {
    if (!activeDrive) return;
    try {
      const res = await api.rebuildDrive(activeDrive.id);
      onNotify('ok', `Rebuilt ${res.rebuiltVersions} version(s) from Telegram channel`);
      await loadFiles();
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const handleUnlock = async () => {
    if (!activeDrive || !recoverPass) return;
    try {
      await api.recoverEncryption(activeDrive.id, recoverPass);
      setRecoverPass('');
      onNotify('ok', 'Drive unlocked in OS Keyring');
      await onRefreshDrives();
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  if (!activeDrive) {
    return <div className="card">No drive configured yet.</div>;
  }

  return (
    <div
      onDragEnter={handleDragEnter}
      onDragLeave={handleDragLeave}
      onDragOver={handleDragOver}
      onDrop={handleDrop}
      style={{ minHeight: 'calc(100vh - 140px)' }}
    >
      <input
        ref={fileInputRef}
        type="file"
        multiple
        style={{ display: 'none' }}
        onChange={(e) => {
          if (e.target.files?.length) {
            void uploadFileList(e.target.files);
            e.target.value = '';
          }
        }}
      />

      {dragging && (
        <div className="dropzone-overlay">
          <div className="dropzone-box">
            <div className="dropzone-icon">☁️</div>
            <h2 style={{ margin: '0 0 6px' }}>Drop files to upload</h2>
            <p className="muted" style={{ margin: 0 }}>
              Uploading to <strong>{currentPath ? `/${currentPath}` : 'Root folder'}</strong>
              {activeDrive.encrypted ? ' (end-to-end encrypted)' : ''}
            </p>
          </div>
        </div>
      )}

      {activeDrive.encrypted && !activeDrive.unlocked && (
        <div className="card">
          <div className="warning">
            This drive is encrypted and locked. Enter your recovery passphrase to unlock it in your OS Keyring.
          </div>
          <div className="row">
            <input
              type="password"
              placeholder="Recovery passphrase"
              value={recoverPass}
              onChange={(e) => setRecoverPass(e.target.value)}
            />
            <button onClick={() => void handleUnlock()}>Unlock Drive</button>
          </div>
        </div>
      )}

      <div className="row" style={{ justifyContent: 'space-between', marginBottom: 14 }}>
        <div className="search-box">
          <span className="search-icon">🔍</span>
          <input
            type="text"
            placeholder={showTrash ? 'Filter trash...' : 'Search files (offline SQLite)...'}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
        <div className="row">
          {!showTrash && (
            <>
              <button className="secondary" onClick={() => setFolderModalOpen(true)}>
                + New Folder
              </button>
              <button onClick={() => fileInputRef.current?.click()}>Upload Files</button>
            </>
          )}
          <button className="secondary" onClick={() => void handleRebuild()} title="Rebuild local SQLite index from Telegram channel">
            ↻ Sync Channel
          </button>
        </div>
      </div>

      {!showTrash && (
        <div className="breadcrumbs">
          <button
            className={`crumb-btn ${currentPath === '' ? 'current' : ''}`}
            onClick={() => navigateToFolder('')}
          >
            Home
          </button>
          {currentPath
            .split('/')
            .filter(Boolean)
            .map((seg, idx, arr) => {
              const target = arr.slice(0, idx + 1).join('/');
              const isLast = idx === arr.length - 1;
              return (
                <React.Fragment key={target}>
                  <span className="muted">/</span>
                  <button
                    className={`crumb-btn ${isLast ? 'current' : ''}`}
                    onClick={() => navigateToFolder(target)}
                  >
                    {seg}
                  </button>
                </React.Fragment>
              );
            })}
        </div>
      )}

      {files.length === 0 && !loading ? (
        showTrash ? (
          <div className="card" style={{ textAlign: 'center', padding: '44px 20px' }}>
            <div style={{ fontSize: '2rem', marginBottom: 8 }}>🗑️</div>
            <h3 style={{ marginBottom: 4 }}>Trash is empty</h3>
            <p className="muted">Deleted files appear here and can be restored anytime.</p>
          </div>
        ) : (
          <div
            className={`empty-dropzone ${dragging ? 'dragging' : ''}`}
            onClick={() => fileInputRef.current?.click()}
          >
            <div style={{ fontSize: '2.2rem', marginBottom: 8 }}>⬆️</div>
            <h3 style={{ margin: '0 0 6px' }}>Drop files here or click to upload</h3>
            <p className="muted" style={{ margin: 0 }}>
              Supports up to {formatBytes(activeDrive.maxFileSize)} per Telegram message (larger files auto-split)
            </p>
          </div>
        )
      ) : (
        <div className="file-table-wrap">
          <table>
            <thead>
              <tr>
                <th>Name</th>
                <th style={{ width: 110 }}>Size</th>
                <th style={{ width: 190 }}>Modified</th>
                <th style={{ width: 250 }}>Actions</th>
              </tr>
            </thead>
            <tbody>
              {files.map((f) => (
                <tr key={f.id}>
                  <td>
                    {f.isFolder ? (
                      <button
                        className="file-name-btn"
                        onClick={() => {
                          navigateToFolder(f.fullPath);
                          setSearch('');
                        }}
                      >
                        <span>{fileIcon(f)}</span>
                        <span>{f.name}</span>
                      </button>
                    ) : (
                      <div className="file-name-cell">
                        <span>{fileIcon(f)}</span>
                        <span>{search ? f.fullPath : f.name}</span>
                      </div>
                    )}
                  </td>
                  <td className="muted">{f.isFolder ? '—' : formatBytes(f.size)}</td>
                  <td className="muted">{new Date(f.updatedAt).toLocaleString()}</td>
                  <td>
                    <div className="row" style={{ gap: 4 }}>
                      {!f.isFolder && !f.trashed && (
                        <>
                          <a className="action-link" href={api.downloadUrl(activeDrive.id, f.id)}>
                            Download
                          </a>
                          <button className="ghost" onClick={() => void openVersions(f)}>
                            Versions
                          </button>
                        </>
                      )}
                      {!f.trashed ? (
                        <>
                          <button
                            className="ghost"
                            onClick={() => {
                              setRenameTarget(f);
                              setRenameValue(f.fullPath);
                            }}
                          >
                            Rename
                          </button>
                          <button
                            className="ghost"
                            style={{ color: '#f87171' }}
                            onClick={() =>
                              void api
                                .trashFile(activeDrive.id, f.id)
                                .then(() => {
                                  onNotify('ok', `Moved "${f.name}" to Trash`);
                                  return loadFiles();
                                })
                                .catch((ex) => onNotify('err', ex instanceof Error ? ex.message : String(ex)))
                            }
                          >
                            Trash
                          </button>
                        </>
                      ) : (
                        <>
                          <button
                            className="secondary"
                            onClick={() =>
                              void api
                                .restoreFile(activeDrive.id, f.id)
                                .then(() => {
                                  onNotify('ok', `Restored "${f.name}"`);
                                  return loadFiles();
                                })
                                .catch((ex) => onNotify('err', ex instanceof Error ? ex.message : String(ex)))
                            }
                          >
                            Restore
                          </button>
                          <button
                            className="danger"
                            onClick={() => {
                              if (!window.confirm(`Permanently delete "${f.name}" from both TeleDrive and your Telegram channel? This cannot be undone.`)) {
                                return;
                              }
                              void api
                                .permanentDeleteFile(activeDrive.id, f.id)
                                .then(() => {
                                  onNotify('ok', `Permanently deleted "${f.name}" from Telegram channel`);
                                  return loadFiles();
                                })
                                .catch((ex) => onNotify('err', ex instanceof Error ? ex.message : String(ex)));
                            }}
                          >
                            Delete Forever
                          </button>
                        </>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {folderModalOpen && (
        <div className="modal-backdrop" onClick={() => setFolderModalOpen(false)}>
          <form className="modal col" onClick={(e) => e.stopPropagation()} onSubmit={(e) => void handleCreateFolder(e)}>
            <h3 style={{ margin: 0 }}>Create New Folder</h3>
            <p className="muted" style={{ margin: 0 }}>
              Location: <code>/{currentPath}</code>
            </p>
            <input
              type="text"
              autoFocus
              placeholder="Folder name"
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              required
            />
            <div className="row" style={{ justifyContent: 'flex-end' }}>
              <button type="button" className="secondary" onClick={() => setFolderModalOpen(false)}>
                Cancel
              </button>
              <button type="submit">Create Folder</button>
            </div>
          </form>
        </div>
      )}

      {renameTarget && (
        <div className="modal-backdrop" onClick={() => setRenameTarget(null)}>
          <form className="modal col" onClick={(e) => e.stopPropagation()} onSubmit={(e) => void handleRenameSubmit(e)}>
            <h3 style={{ margin: 0 }}>Rename / Move</h3>
            <input
              type="text"
              autoFocus
              value={renameValue}
              onChange={(e) => setRenameValue(e.target.value)}
              required
            />
            <div className="row" style={{ justifyContent: 'flex-end' }}>
              <button type="button" className="secondary" onClick={() => setRenameTarget(null)}>
                Cancel
              </button>
              <button type="submit">Save</button>
            </div>
          </form>
        </div>
      )}

      {selectedFile && (
        <div className="drawer-backdrop" onClick={() => setSelectedFile(null)}>
          <div className="drawer col" onClick={(e) => e.stopPropagation()}>
            <div className="row" style={{ justifyContent: 'space-between' }}>
              <h3 style={{ margin: 0 }}>Version History</h3>
              <button className="ghost" onClick={() => setSelectedFile(null)}>✕</button>
            </div>
            <div className="muted">{selectedFile.fullPath}</div>

            {backupFolders.length > 0 && (
              <div className="card" style={{ background: 'var(--surface-2)', margin: 0 }}>
                <div className="col">
                  <strong style={{ fontSize: '0.88rem' }}>Restore destination (approved folder)</strong>
                  <select value={restoreFolderId} onChange={(e) => setRestoreFolderId(e.target.value)}>
                    {backupFolders.map((bf) => (
                      <option key={bf.id} value={bf.id}>
                        {bf.localPath}
                      </option>
                    ))}
                  </select>
                  <input
                    type="text"
                    placeholder="Relative path (e.g. restored/file.txt)"
                    value={restoreDest}
                    onChange={(e) => setRestoreDest(e.target.value)}
                  />
                </div>
              </div>
            )}

            <div className="col">
              {versions.map((v) => (
                <div
                  key={v.id}
                  className="card"
                  style={{ background: 'var(--surface-2)', margin: 0, padding: 14 }}
                >
                  <div className="row" style={{ justifyContent: 'space-between', marginBottom: 6 }}>
                    <strong>Version {v.versionNum}</strong>
                    <span className={`badge ${v.encrypted ? 'ok' : ''}`}>
                      {v.encrypted ? 'Encrypted' : 'Standard'}
                    </span>
                  </div>
                  <div className="muted" style={{ marginBottom: 10 }}>
                    {formatBytes(v.size)} • {new Date(v.createdAt).toLocaleString()}
                  </div>
                  <div className="row">
                    <a
                      className="action-link"
                      style={{ background: 'var(--surface)' }}
                      href={api.downloadUrl(activeDrive.id, selectedFile.id, v.id)}
                    >
                      Download v{v.versionNum}
                    </a>
                    {backupFolders.length > 0 && (
                      <button
                        className="secondary"
                        onClick={async () => {
                          try {
                            const r = await api.restoreVersionToFolder(restoreFolderId, v.id, restoreDest);
                            onNotify('ok', `Restored v${v.versionNum} to ${r.restoredPath}`);
                          } catch (ex) {
                            onNotify('err', ex instanceof Error ? ex.message : String(ex));
                          }
                        }}
                      >
                        Restore to Folder
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
