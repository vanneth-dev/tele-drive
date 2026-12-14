import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { api, BackupFolder, Drive, FileEntry, FileVersion, formatBytes } from '../api';

interface Props {
  activeDrive: Drive | null;
  showTrash: boolean;
  uploadTriggerRef: React.MutableRefObject<(() => void) | null>;
  onNotify: (kind: 'ok' | 'err', text: string) => void;
  onRefreshDrives: () => Promise<void>;
}

type PreviewKind = 'image' | 'video' | 'audio' | 'pdf' | 'text' | 'folder' | 'other';
type SortBy = 'name' | 'date' | 'size';
type ViewMode = 'list' | 'grid';

function getPreviewKind(entry: FileEntry): PreviewKind {
  if (entry.isFolder) return 'folder';
  const name = entry.name.toLowerCase();
  const mime = (entry.mimeType || '').toLowerCase();
  if (mime.startsWith('image/') || /\.(png|jpe?g|gif|webp|svg|bmp|heic)$/.test(name)) return 'image';
  if (mime.startsWith('video/') || /\.(mp4|mov|webm|mkv|avi)$/.test(name)) return 'video';
  if (mime.startsWith('audio/') || /\.(mp3|wav|flac|m4a|ogg|aac)$/.test(name)) return 'audio';
  if (mime === 'application/pdf' || name.endsWith('.pdf')) return 'pdf';
  if (
    mime.startsWith('text/') ||
    mime === 'application/json' ||
    /\.(txt|md|json|ya?ml|xml|csv|log|ts|tsx|js|jsx|go|py|rs|sh|css|html|env|sql|ini|toml)$/.test(name)
  ) {
    return 'text';
  }
  return 'other';
}

function fileIcon(entry: FileEntry): string {
  if (entry.isFolder) return '📁';
  switch (getPreviewKind(entry)) {
    case 'image':
      return '🖼️';
    case 'video':
      return '🎬';
    case 'audio':
      return '🎵';
    case 'pdf':
      return '📕';
    case 'text':
      return '📄';
    default:
      if (/\.(zip|tar|gz|7z|rar)$/.test(entry.name.toLowerCase())) return '📦';
      return '📎';
  }
}

interface UploadItem {
  file: File;
  relativePath?: string;
}

async function readAllDirectoryEntries(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  const all: FileSystemEntry[] = [];
  while (true) {
    const batch = await new Promise<FileSystemEntry[]>((resolve, reject) => {
      reader.readEntries(resolve, reject);
    });
    if (!batch.length) break;
    all.push(...batch);
  }
  return all;
}

async function collectDroppedItems(dataTransfer: DataTransfer): Promise<UploadItem[]> {
  const items = Array.from(dataTransfer.items || []);
  const entries = items
    .map((it) => (typeof it.webkitGetAsEntry === 'function' ? it.webkitGetAsEntry() : null))
    .filter((e): e is FileSystemEntry => e !== null);

  if (entries.length === 0) {
    return Array.from(dataTransfer.files || []).map((file) => ({ file }));
  }

  const out: UploadItem[] = [];
  const walk = async (entry: FileSystemEntry, prefix: string) => {
    if (entry.isFile) {
      const file = await new Promise<File>((resolve, reject) => {
        (entry as FileSystemFileEntry).file(resolve, reject);
      });
      const rel = prefix ? `${prefix}/${entry.name}` : entry.name;
      out.push({ file, relativePath: rel });
    } else if (entry.isDirectory) {
      const dirReader = (entry as FileSystemDirectoryEntry).createReader();
      const children = await readAllDirectoryEntries(dirReader);
      const nextPrefix = prefix ? `${prefix}/${entry.name}` : entry.name;
      for (const child of children) {
        await walk(child, nextPrefix);
      }
    }
  };

  for (const entry of entries) {
    await walk(entry, '');
  }
  return out;
}

function triggerBrowserBlobDownload(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 5000);
}

async function saveBlobWithPicker(blob: Blob, filename: string): Promise<'picker' | 'fallback' | 'cancelled'> {
  const picker = (window as unknown as {
    showSaveFilePicker?: (opts: { suggestedName?: string }) => Promise<{
      createWritable: () => Promise<{ write: (data: Blob) => Promise<void>; close: () => Promise<void> }>;
    }>;
  }).showSaveFilePicker;

  if (typeof picker === 'function') {
    try {
      const handle = await picker({ suggestedName: filename });
      const writable = await handle.createWritable();
      await writable.write(blob);
      await writable.close();
      return 'picker';
    } catch (ex) {
      if (ex instanceof DOMException && ex.name === 'AbortError') {
        return 'cancelled';
      }
    }
  }
  triggerBrowserBlobDownload(blob, filename);
  return 'fallback';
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
  const folderInputRef = useRef<HTMLInputElement | null>(null);

  const [viewMode, setViewMode] = useState<ViewMode>('list');
  const [sortBy, setSortBy] = useState<SortBy>('name');
  const [sortAsc, setSortAsc] = useState(true);

  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [activeEntry, setActiveEntry] = useState<FileEntry | null>(null);
  const [inspectorOpen, setInspectorOpen] = useState(true);
  const [quickLookOpen, setQuickLookOpen] = useState(false);
  const [textPreview, setTextPreview] = useState<string>('');
  const [textPreviewLoading, setTextPreviewLoading] = useState(false);

  const [versions, setVersions] = useState<FileVersion[]>([]);
  const [backupFolders, setBackupFolders] = useState<BackupFolder[]>([]);
  const [restoreFolderId, setRestoreFolderId] = useState('');
  const [restoreDest, setRestoreDest] = useState('');
  const [downloadingBatch, setDownloadingBatch] = useState(false);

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
    setSelectedIds(new Set());
    setActiveEntry(null);
    setQuickLookOpen(false);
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

  const sortedFiles = useMemo(() => {
    const copy = [...files];
    copy.sort((a, b) => {
      // Folders always appear first like macOS Finder / Explorer
      if (a.isFolder !== b.isFolder) return a.isFolder ? -1 : 1;
      let cmp = 0;
      if (sortBy === 'size') {
        cmp = a.size - b.size;
      } else if (sortBy === 'date') {
        cmp = new Date(a.updatedAt).getTime() - new Date(b.updatedAt).getTime();
      } else {
        cmp = a.name.localeCompare(b.name, undefined, { sensitivity: 'base' });
      }
      return sortAsc ? cmp : -cmp;
    });
    return copy;
  }, [files, sortBy, sortAsc]);

  // Load versions and text preview whenever activeEntry changes
  useEffect(() => {
    if (!activeDrive || !activeEntry || activeEntry.isFolder) {
      setVersions([]);
      setTextPreview('');
      return;
    }
    setRestoreDest(`restored-${activeEntry.name}`);
    api
      .listVersions(activeDrive.id, activeEntry.id)
      .then((res) => setVersions(res.versions || []))
      .catch(() => setVersions([]));

    if (getPreviewKind(activeEntry) === 'text' && activeEntry.size <= 512 * 1024) {
      setTextPreviewLoading(true);
      fetch(api.downloadUrl(activeDrive.id, activeEntry.id, undefined, true), { credentials: 'same-origin' })
        .then((r) => (r.ok ? r.text() : Promise.reject(new Error(`HTTP ${r.status}`))))
        .then((txt) => setTextPreview(txt.slice(0, 60000)))
        .catch(() => setTextPreview('(Could not load text preview)'))
        .finally(() => setTextPreviewLoading(false));
    } else {
      setTextPreview('');
    }
  }, [activeDrive, activeEntry]);

  // Keyboard shortcuts: Ctrl/Cmd+A select all, Spacebar Quick Look, Escape close
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement | null)?.tagName;
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;

      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'a') {
        if (sortedFiles.length > 0) {
          e.preventDefault();
          setSelectedIds(new Set(sortedFiles.map((f) => f.id)));
        }
      } else if (e.key === ' ' && activeEntry) {
        e.preventDefault();
        setQuickLookOpen((v) => !v);
      } else if (e.key === 'Escape') {
        if (quickLookOpen) {
          setQuickLookOpen(false);
        } else if (selectedIds.size > 0) {
          setSelectedIds(new Set());
        }
      } else if (quickLookOpen && activeEntry && (e.key === 'ArrowRight' || e.key === 'ArrowLeft')) {
        e.preventDefault();
        const idx = sortedFiles.findIndex((f) => f.id === activeEntry.id);
        if (idx >= 0) {
          const nextIdx = e.key === 'ArrowRight' ? (idx + 1) % sortedFiles.length : (idx - 1 + sortedFiles.length) % sortedFiles.length;
          setActiveEntry(sortedFiles[nextIdx]);
          setSelectedIds(new Set([sortedFiles[nextIdx].id]));
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [sortedFiles, activeEntry, quickLookOpen, selectedIds.size]);

  const uploadItems = useCallback(
    async (items: UploadItem[]) => {
      if (!activeDrive || !items.length) return;
      let okCount = 0;
      for (const item of items) {
        try {
          await api.uploadFile(activeDrive.id, currentPath, item.file, item.relativePath);
          okCount++;
        } catch (ex) {
          onNotify('err', `Failed to upload ${item.relativePath || item.file.name}: ${ex instanceof Error ? ex.message : String(ex)}`);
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
    void collectDroppedItems(e.dataTransfer).then((items) => {
      if (items.length > 0) {
        void uploadItems(items);
      }
      e.dataTransfer.clearData();
    });
  };

  const toggleSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const handleRowClick = (f: FileEntry, e: React.MouseEvent) => {
    setActiveEntry(f);
    setInspectorOpen(true);
    if (e.metaKey || e.ctrlKey) {
      toggleSelect(f.id);
    } else if (e.shiftKey && activeEntry) {
      const a = sortedFiles.findIndex((x) => x.id === activeEntry.id);
      const b = sortedFiles.findIndex((x) => x.id === f.id);
      if (a >= 0 && b >= 0) {
        const [lo, hi] = a < b ? [a, b] : [b, a];
        setSelectedIds(new Set(sortedFiles.slice(lo, hi + 1).map((x) => x.id)));
      }
    } else {
      setSelectedIds(new Set([f.id]));
    }
  };

  const handleRowDoubleClick = (f: FileEntry) => {
    if (f.isFolder && !showTrash) {
      navigateToFolder(f.fullPath);
      setSearch('');
    } else if (!f.isFolder) {
      setActiveEntry(f);
      setQuickLookOpen(true);
    }
  };

  const allSelected = sortedFiles.length > 0 && sortedFiles.every((f) => selectedIds.has(f.id));
  const toggleSelectAll = () => {
    if (allSelected) {
      setSelectedIds(new Set());
    } else {
      setSelectedIds(new Set(sortedFiles.map((f) => f.id)));
    }
  };

  const selectedList = useMemo(
    () => sortedFiles.filter((f) => selectedIds.has(f.id)),
    [sortedFiles, selectedIds]
  );

  const handleSaveSingleFile = async (f: FileEntry, usePicker: boolean) => {
    if (!activeDrive || f.isFolder) return;
    if (!usePicker) {
      const a = document.createElement('a');
      a.href = api.downloadUrl(activeDrive.id, f.id);
      a.download = f.name;
      document.body.appendChild(a);
      a.click();
      a.remove();
      return;
    }
    setDownloadingBatch(true);
    try {
      const res = await fetch(api.downloadUrl(activeDrive.id, f.id), { credentials: 'same-origin' });
      if (!res.ok) throw new Error(`Download failed (${res.status})`);
      const blob = await res.blob();
      const status = await saveBlobWithPicker(blob, f.name);
      if (status === 'picker') onNotify('ok', `Saved ${f.name}`);
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    } finally {
      setDownloadingBatch(false);
    }
  };

  const handleDownloadSelected = async (usePicker = false) => {
    if (!activeDrive || selectedList.length === 0) return;
    if (selectedList.length === 1 && !selectedList[0].isFolder) {
      await handleSaveSingleFile(selectedList[0], usePicker);
      return;
    }
    if (selectedList.length === 1 && selectedList[0].isFolder && !usePicker) {
      const a = document.createElement('a');
      a.href = api.folderDownloadUrl(activeDrive.id, selectedList[0].fullPath);
      a.download = `${selectedList[0].name}.zip`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      return;
    }
    setDownloadingBatch(true);
    try {
      const { blob, filename } = await api.downloadSelectedZip(
        activeDrive.id,
        selectedList.map((f) => f.id)
      );
      if (usePicker) {
        const status = await saveBlobWithPicker(blob, filename);
        if (status === 'picker') onNotify('ok', `Saved ${filename}`);
      } else {
        triggerBrowserBlobDownload(blob, filename);
        onNotify('ok', `Downloading ${filename}`);
      }
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    } finally {
      setDownloadingBatch(false);
    }
  };

  const handleDownloadCurrentFolder = () => {
    if (!activeDrive) return;
    const a = document.createElement('a');
    a.href = api.folderDownloadUrl(activeDrive.id, currentPath);
    a.download = `${currentPath ? currentPath.split('/').pop() : activeDrive.name}.zip`;
    document.body.appendChild(a);
    a.click();
    a.remove();
  };

  const handleBatchTrash = async () => {
    if (!activeDrive || selectedList.length === 0) return;
    let ok = 0;
    for (const f of selectedList) {
      try {
        await api.trashFile(activeDrive.id, f.id);
        ok++;
      } catch (ex) {
        onNotify('err', `Failed to trash ${f.name}: ${ex instanceof Error ? ex.message : String(ex)}`);
      }
    }
    if (ok > 0) {
      onNotify('ok', `Moved ${ok} item${ok > 1 ? 's' : ''} to Trash`);
      setSelectedIds(new Set());
      setActiveEntry(null);
      await loadFiles();
    }
  };

  const handleBatchRestore = async () => {
    if (!activeDrive || selectedList.length === 0) return;
    let ok = 0;
    for (const f of selectedList) {
      try {
        await api.restoreFile(activeDrive.id, f.id);
        ok++;
      } catch (ex) {
        onNotify('err', `Failed to restore ${f.name}: ${ex instanceof Error ? ex.message : String(ex)}`);
      }
    }
    if (ok > 0) {
      onNotify('ok', `Restored ${ok} item${ok > 1 ? 's' : ''}`);
      setSelectedIds(new Set());
      setActiveEntry(null);
      await loadFiles();
    }
  };

  const handleBatchDeleteForever = async () => {
    if (!activeDrive || selectedList.length === 0) return;
    if (!window.confirm(`Permanently delete ${selectedList.length} item(s) from both TeleDrive and your Telegram channel? This cannot be undone.`)) {
      return;
    }
    let ok = 0;
    for (const f of selectedList) {
      try {
        await api.permanentDeleteFile(activeDrive.id, f.id);
        ok++;
      } catch (ex) {
        onNotify('err', `Failed to delete ${f.name}: ${ex instanceof Error ? ex.message : String(ex)}`);
      }
    }
    if (ok > 0) {
      onNotify('ok', `Permanently deleted ${ok} item${ok > 1 ? 's' : ''}`);
      setSelectedIds(new Set());
      setActiveEntry(null);
      await loadFiles();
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

  const goParentFolder = () => {
    if (!currentPath) return;
    const parts = currentPath.split('/').filter(Boolean);
    parts.pop();
    navigateToFolder(parts.join('/'));
  };

  if (!activeDrive) {
    return <div className="card">No drive configured yet.</div>;
  }

  const renderPreviewContent = (entry: FileEntry, modalMode: boolean) => {
    const kind = getPreviewKind(entry);
    if (kind === 'folder') {
      return (
        <div className="col" style={{ alignItems: 'center', textAlign: 'center', padding: 12 }}>
          <div style={{ fontSize: modalMode ? '4rem' : '3rem' }}>📁</div>
          <strong>{entry.name}</strong>
          <span className="muted">Folder · Double-click to open or download as .zip</span>
        </div>
      );
    }
    const inlineSrc = api.downloadUrl(activeDrive.id, entry.id, undefined, true);
    if (kind === 'image') {
      return <img src={inlineSrc} alt={entry.name} />;
    }
    if (kind === 'video') {
      return <video src={inlineSrc} controls preload="metadata" />;
    }
    if (kind === 'audio') {
      return <audio src={inlineSrc} controls style={{ width: '100%' }} />;
    }
    if (kind === 'pdf') {
      return modalMode ? (
        <iframe src={inlineSrc} title={entry.name} />
      ) : (
        <div className="col" style={{ alignItems: 'center', textAlign: 'center', padding: 12 }}>
          <div style={{ fontSize: '2.8rem' }}>📕</div>
          <span className="muted">PDF Document · Click Quick Look to read inline</span>
        </div>
      );
    }
    if (kind === 'text') {
      if (textPreviewLoading) {
        return <span className="muted">Loading text preview...</span>;
      }
      return <pre className="preview-text">{textPreview || '(Empty text file)'}</pre>;
    }
    return (
      <div className="col" style={{ alignItems: 'center', textAlign: 'center', padding: 12 }}>
        <div style={{ fontSize: '2.8rem' }}>{fileIcon(entry)}</div>
        <span className="muted">{entry.mimeType || 'Binary file'} · Click Save to download</span>
      </div>
    );
  };

  return (
    <div
      className="finder-shell"
      onDragEnter={handleDragEnter}
      onDragLeave={handleDragLeave}
      onDragOver={handleDragOver}
      onDrop={handleDrop}
    >
      <input
        ref={fileInputRef}
        type="file"
        multiple
        style={{ display: 'none' }}
        onChange={(e) => {
          if (e.target.files?.length) {
            const list = Array.from(e.target.files).map((file) => ({ file }));
            void uploadItems(list);
            e.target.value = '';
          }
        }}
      />
      <input
        ref={folderInputRef}
        type="file"
        multiple
        // @ts-expect-error webkitdirectory is standard in Chromium/Firefox/Safari for folder upload
        webkitdirectory=""
        directory=""
        style={{ display: 'none' }}
        onChange={(e) => {
          if (e.target.files?.length) {
            const list = Array.from(e.target.files).map((file) => {
              const rel = (file as File & { webkitRelativePath?: string }).webkitRelativePath;
              return { file, relativePath: rel || file.name };
            });
            void uploadItems(list);
            e.target.value = '';
          }
        }}
      />

      {dragging && (
        <div className="dropzone-overlay">
          <div className="dropzone-box">
            <div className="dropzone-icon">☁️</div>
            <h2 style={{ margin: '0 0 6px' }}>Drop files or folders to upload</h2>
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

      {/* Finder Toolbar */}
      <div className="finder-toolbar">
        <div className="row" style={{ gap: 8, flex: 1, minWidth: 260 }}>
          {!showTrash && (
            <button
              className="secondary"
              onClick={goParentFolder}
              disabled={!currentPath}
              title="Go up one folder"
            >
              ← Back
            </button>
          )}
          <div className="search-box">
            <span className="search-icon">🔍</span>
            <input
              type="text"
              placeholder={showTrash ? 'Filter trash...' : 'Search files & folders...'}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>
        </div>

        <div className="row" style={{ gap: 8 }}>
          <div className="segmented" role="group" aria-label="View mode">
            <button
              type="button"
              className={viewMode === 'list' ? 'active' : ''}
              onClick={() => setViewMode('list')}
              title="List view"
            >
              ☰ List
            </button>
            <button
              type="button"
              className={viewMode === 'grid' ? 'active' : ''}
              onClick={() => setViewMode('grid')}
              title="Icon grid view"
            >
              ⊞ Grid
            </button>
          </div>

          <select
            value={`${sortBy}:${sortAsc ? 'asc' : 'desc'}`}
            onChange={(e) => {
              const [k, dir] = e.target.value.split(':');
              setSortBy(k as SortBy);
              setSortAsc(dir === 'asc');
            }}
            title="Sort items"
          >
            <option value="name:asc">Name (A → Z)</option>
            <option value="name:desc">Name (Z → A)</option>
            <option value="date:desc">Newest first</option>
            <option value="date:asc">Oldest first</option>
            <option value="size:desc">Largest first</option>
          </select>

          <button
            type="button"
            className="secondary"
            onClick={() => setInspectorOpen((v) => !v)}
            title="Toggle Finder Preview & Inspector pane"
          >
            {inspectorOpen ? 'Hide Preview' : 'Show Preview'}
          </button>

          {!showTrash && (
            <>
              <button className="secondary" onClick={() => setFolderModalOpen(true)}>
                + New Folder
              </button>
              <button className="secondary" onClick={() => folderInputRef.current?.click()}>
                Upload Folder
              </button>
              <button onClick={() => fileInputRef.current?.click()}>Upload Files</button>
              {files.length > 0 && (
                <button
                  className="secondary"
                  onClick={handleDownloadCurrentFolder}
                  title="Download this entire folder as a .zip archive"
                >
                  ⬇ Download Folder (.zip)
                </button>
              )}
            </>
          )}
          <button className="secondary" onClick={() => void handleRebuild()} title="Sync index from Telegram channel">
            ↻ Sync
          </button>
        </div>
      </div>

      {/* Path Breadcrumbs + Select All Quick Control */}
      <div className="row" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
        {!showTrash ? (
          <div className="breadcrumbs" style={{ marginBottom: 0 }}>
            <button
              className={`crumb-btn ${currentPath === '' ? 'current' : ''}`}
              onClick={() => navigateToFolder('')}
            >
              🏠 Home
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
        ) : (
          <div className="muted">Trash — select items to restore or permanently delete</div>
        )}

        {sortedFiles.length > 0 && (
          <div className="row" style={{ gap: 8 }}>
            <span className="muted">{sortedFiles.length} item{sortedFiles.length === 1 ? '' : 's'}</span>
            <button type="button" className="ghost" onClick={toggleSelectAll}>
              {allSelected ? 'Deselect All' : 'Select All'}
            </button>
          </div>
        )}
      </div>

      {/* Multi-Select Batch Action Bar */}
      {selectedList.length > 0 && (
        <div className="finder-selection-bar">
          <div className="row" style={{ gap: 10 }}>
            <strong>{selectedList.length} selected</strong>
            <button type="button" className="ghost" onClick={toggleSelectAll}>
              {allSelected ? 'Clear Selection' : `Select All (${sortedFiles.length})`}
            </button>
          </div>
          <div className="row" style={{ gap: 8 }}>
            {!showTrash ? (
              <>
                <button
                  type="button"
                  disabled={downloadingBatch}
                  onClick={() => void handleDownloadSelected(false)}
                >
                  {downloadingBatch
                    ? 'Preparing...'
                    : selectedList.length === 1 && !selectedList[0].isFolder
                    ? '⬇ Download'
                    : '⬇ Download Selected (.zip)'}
                </button>
                <button
                  type="button"
                  className="secondary"
                  disabled={downloadingBatch}
                  onClick={() => void handleDownloadSelected(true)}
                  title="Choose where to save on your computer"
                >
                  💾 Save As...
                </button>
                {selectedList.length === 1 && (
                  <button
                    type="button"
                    className="secondary"
                    onClick={() => {
                      setRenameTarget(selectedList[0]);
                      setRenameValue(selectedList[0].fullPath);
                    }}
                  >
                    Rename
                  </button>
                )}
                <button type="button" className="danger" onClick={() => void handleBatchTrash()}>
                  Move to Trash
                </button>
              </>
            ) : (
              <>
                <button type="button" className="secondary" onClick={() => void handleBatchRestore()}>
                  Restore Selected
                </button>
                <button type="button" className="danger" onClick={() => void handleBatchDeleteForever()}>
                  Delete Forever
                </button>
              </>
            )}
          </div>
        </div>
      )}

      {/* Finder Main Area + Right Preview Inspector */}
      {sortedFiles.length === 0 && !loading ? (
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
            <h3 style={{ margin: '0 0 6px' }}>Drop files or folders here, or click to upload</h3>
            <p className="muted" style={{ margin: 0 }}>
              Supports up to {formatBytes(activeDrive.maxFileSize)} per Telegram message (larger files auto-split)
            </p>
          </div>
        )
      ) : (
        <div className="finder-split">
          <div className="finder-main">
            {viewMode === 'grid' ? (
              <div className="finder-grid">
                {sortedFiles.map((f) => {
                  const isSel = selectedIds.has(f.id);
                  const isImg = !f.isFolder && !f.trashed && getPreviewKind(f) === 'image';
                  return (
                    <div
                      key={f.id}
                      className={`finder-card ${isSel ? 'selected' : ''}`}
                      onClick={(e) => handleRowClick(f, e)}
                      onDoubleClick={() => handleRowDoubleClick(f)}
                    >
                      <input
                        type="checkbox"
                        className="finder-card-check"
                        checked={isSel}
                        onClick={(e) => e.stopPropagation()}
                        onChange={() => {
                          setActiveEntry(f);
                          toggleSelect(f.id);
                        }}
                        aria-label={`Select ${f.name}`}
                      />
                      {isImg ? (
                        <img
                          className="finder-card-thumb"
                          src={api.downloadUrl(activeDrive.id, f.id, undefined, true)}
                          alt={f.name}
                          loading="lazy"
                        />
                      ) : (
                        <div className="finder-card-icon">{fileIcon(f)}</div>
                      )}
                      <div className="finder-card-name" title={f.name}>
                        {search ? f.fullPath : f.name}
                      </div>
                      <div className="finder-card-meta">
                        {f.isFolder ? 'Folder' : formatBytes(f.size)}
                      </div>
                    </div>
                  );
                })}
              </div>
            ) : (
              <div className="file-table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th style={{ width: 38 }}>
                        <input
                          type="checkbox"
                          checked={allSelected}
                          onChange={toggleSelectAll}
                          aria-label="Select all items"
                        />
                      </th>
                      <th>Name</th>
                      <th style={{ width: 100 }}>Size</th>
                      <th style={{ width: 175 }}>Modified</th>
                      <th style={{ width: 220 }}>Quick Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {sortedFiles.map((f) => {
                      const isSel = selectedIds.has(f.id);
                      return (
                        <tr
                          key={f.id}
                          className={isSel ? 'finder-row-selected' : ''}
                          onClick={(e) => handleRowClick(f, e)}
                          onDoubleClick={() => handleRowDoubleClick(f)}
                          style={{ cursor: 'pointer' }}
                        >
                          <td onClick={(e) => e.stopPropagation()}>
                            <input
                              type="checkbox"
                              checked={isSel}
                              onChange={() => {
                                setActiveEntry(f);
                                toggleSelect(f.id);
                              }}
                              aria-label={`Select ${f.name}`}
                            />
                          </td>
                          <td>
                            {f.isFolder ? (
                              <button
                                className="file-name-btn"
                                onClick={(e) => {
                                  e.stopPropagation();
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
                          <td className="muted">{f.isFolder ? 'Folder' : formatBytes(f.size)}</td>
                          <td className="muted">{new Date(f.updatedAt).toLocaleString()}</td>
                          <td onClick={(e) => e.stopPropagation()}>
                            <div className="row" style={{ gap: 4 }}>
                              {!f.trashed && (
                                <>
                                  {f.isFolder ? (
                                    <a
                                      className="action-link"
                                      href={api.folderDownloadUrl(activeDrive.id, f.fullPath)}
                                      title="Download folder as .zip"
                                    >
                                      ⬇ Zip
                                    </a>
                                  ) : (
                                    <>
                                      <button
                                        className="ghost"
                                        onClick={() => {
                                          setActiveEntry(f);
                                          setQuickLookOpen(true);
                                        }}
                                      >
                                        Preview
                                      </button>
                                      <a className="action-link" href={api.downloadUrl(activeDrive.id, f.id)}>
                                        Save
                                      </a>
                                    </>
                                  )}
                                  <button
                                    className="ghost"
                                    onClick={() => {
                                      setRenameTarget(f);
                                      setRenameValue(f.fullPath);
                                    }}
                                  >
                                    Rename
                                  </button>
                                </>
                              )}
                              {f.trashed && (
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
                              )}
                            </div>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </div>

          {/* Finder Preview & Inspector Pane */}
          {inspectorOpen && (
            <aside className="finder-inspector">
              {!activeEntry ? (
                <div className="col" style={{ gap: 8 }}>
                  <strong>Preview &amp; Info</strong>
                  <p className="muted" style={{ margin: 0 }}>
                    Click any file or folder to preview it here, press <strong>Space</strong> for full Quick Look, or double-click a folder to open it.
                  </p>
                  <div className="muted" style={{ fontSize: '0.8rem' }}>
                    Tips:
                    <ul style={{ paddingLeft: 18, margin: '6px 0 0' }}>
                      <li>Use checkboxes or <code>Ctrl/Cmd+A</code> for Select All</li>
                      <li>Drop whole folders or click <strong>Upload Folder</strong></li>
                      <li>Click <strong>Download Folder (.zip)</strong> to save a whole folder</li>
                    </ul>
                  </div>
                </div>
              ) : (
                <>
                  <div className="row" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
                    <strong style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                      {fileIcon(activeEntry)} {activeEntry.name}
                    </strong>
                    {!activeEntry.isFolder && !activeEntry.trashed && (
                      <button
                        type="button"
                        className="secondary"
                        style={{ padding: '4px 9px', fontSize: '0.78rem' }}
                        onClick={() => setQuickLookOpen(true)}
                      >
                        ⤢ Quick Look
                      </button>
                    )}
                  </div>

                  {!activeEntry.trashed && (
                    <div className="preview-box">{renderPreviewContent(activeEntry, false)}</div>
                  )}

                  <div className="col" style={{ gap: 4, fontSize: '0.82rem' }}>
                    <div className="muted">
                      <strong>Path:</strong> /{activeEntry.fullPath}
                    </div>
                    <div className="muted">
                      <strong>Size:</strong> {activeEntry.isFolder ? 'Folder' : formatBytes(activeEntry.size)}
                    </div>
                    <div className="muted">
                      <strong>Modified:</strong> {new Date(activeEntry.updatedAt).toLocaleString()}
                    </div>
                  </div>

                  {!activeEntry.trashed ? (
                    <div className="row" style={{ gap: 6 }}>
                      {activeEntry.isFolder ? (
                        <>
                          <button type="button" onClick={() => navigateToFolder(activeEntry.fullPath)}>
                            Open Folder
                          </button>
                          <a
                            className="action-link"
                            style={{ background: 'var(--surface-2)' }}
                            href={api.folderDownloadUrl(activeDrive.id, activeEntry.fullPath)}
                          >
                            ⬇ Download .zip
                          </a>
                        </>
                      ) : (
                        <>
                          <a
                            className="action-link"
                            style={{ background: 'var(--accent)', color: '#fff' }}
                            href={api.downloadUrl(activeDrive.id, activeEntry.id)}
                          >
                            ⬇ Download
                          </a>
                          <button
                            type="button"
                            className="secondary"
                            disabled={downloadingBatch}
                            onClick={() => void handleSaveSingleFile(activeEntry, true)}
                          >
                            💾 Save As...
                          </button>
                        </>
                      )}
                      <button
                        type="button"
                        className="secondary"
                        onClick={() => {
                          setRenameTarget(activeEntry);
                          setRenameValue(activeEntry.fullPath);
                        }}
                      >
                        Rename
                      </button>
                      <button
                        type="button"
                        className="ghost"
                        style={{ color: '#f87171' }}
                        onClick={() =>
                          void api
                            .trashFile(activeDrive.id, activeEntry.id)
                            .then(() => {
                              onNotify('ok', `Moved "${activeEntry.name}" to Trash`);
                              setActiveEntry(null);
                              return loadFiles();
                            })
                            .catch((ex) => onNotify('err', ex instanceof Error ? ex.message : String(ex)))
                        }
                      >
                        Trash
                      </button>
                    </div>
                  ) : (
                    <div className="row" style={{ gap: 6 }}>
                      <button
                        type="button"
                        className="secondary"
                        onClick={() =>
                          void api
                            .restoreFile(activeDrive.id, activeEntry.id)
                            .then(() => {
                              onNotify('ok', `Restored "${activeEntry.name}"`);
                              setActiveEntry(null);
                              return loadFiles();
                            })
                            .catch((ex) => onNotify('err', ex instanceof Error ? ex.message : String(ex)))
                        }
                      >
                        Restore
                      </button>
                    </div>
                  )}

                  {!activeEntry.isFolder && versions.length > 0 && (
                    <div className="col" style={{ gap: 8, borderTop: '1px solid var(--border)', paddingTop: 10 }}>
                      <strong style={{ fontSize: '0.88rem' }}>Version History ({versions.length})</strong>
                      {backupFolders.length > 0 && (
                        <div className="col" style={{ gap: 6 }}>
                          <select value={restoreFolderId} onChange={(e) => setRestoreFolderId(e.target.value)}>
                            {backupFolders.map((bf) => (
                              <option key={bf.id} value={bf.id}>
                                {bf.localPath}
                              </option>
                            ))}
                          </select>
                          <input
                            type="text"
                            placeholder="Restore path in folder"
                            value={restoreDest}
                            onChange={(e) => setRestoreDest(e.target.value)}
                          />
                        </div>
                      )}
                      {versions.map((v) => (
                        <div
                          key={v.id}
                          className="card"
                          style={{ background: 'var(--surface-2)', margin: 0, padding: 10 }}
                        >
                          <div className="row" style={{ justifyContent: 'space-between', marginBottom: 4 }}>
                            <strong>v{v.versionNum}</strong>
                            <span className={`badge ${v.encrypted ? 'ok' : ''}`}>
                              {v.encrypted ? 'Encrypted' : 'Standard'}
                            </span>
                          </div>
                          <div className="muted" style={{ fontSize: '0.78rem', marginBottom: 6 }}>
                            {formatBytes(v.size)} • {new Date(v.createdAt).toLocaleString()}
                          </div>
                          <div className="row" style={{ gap: 6 }}>
                            <a
                              className="action-link"
                              style={{ background: 'var(--surface)' }}
                              href={api.downloadUrl(activeDrive.id, activeEntry.id, v.id)}
                            >
                              Download v{v.versionNum}
                            </a>
                            {backupFolders.length > 0 && (
                              <button
                                className="secondary"
                                style={{ padding: '4px 8px', fontSize: '0.78rem' }}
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
                  )}
                </>
              )}
            </aside>
          )}
        </div>
      )}

      {/* Full-Screen Quick Look Modal */}
      {quickLookOpen && activeEntry && (
        <div className="modal-backdrop" onClick={() => setQuickLookOpen(false)}>
          <div className="quicklook-modal" onClick={(e) => e.stopPropagation()}>
            <div className="row" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
              <div className="row" style={{ gap: 8 }}>
                <strong>
                  {fileIcon(activeEntry)} {activeEntry.name}
                </strong>
                <span className="muted">
                  {activeEntry.isFolder ? 'Folder' : formatBytes(activeEntry.size)}
                </span>
              </div>
              <div className="row" style={{ gap: 8 }}>
                <button
                  type="button"
                  className="secondary"
                  onClick={() => {
                    const idx = sortedFiles.findIndex((f) => f.id === activeEntry.id);
                    if (idx >= 0) {
                      const prev = sortedFiles[(idx - 1 + sortedFiles.length) % sortedFiles.length];
                      setActiveEntry(prev);
                      setSelectedIds(new Set([prev.id]));
                    }
                  }}
                >
                  ← Prev
                </button>
                <button
                  type="button"
                  className="secondary"
                  onClick={() => {
                    const idx = sortedFiles.findIndex((f) => f.id === activeEntry.id);
                    if (idx >= 0) {
                      const next = sortedFiles[(idx + 1) % sortedFiles.length];
                      setActiveEntry(next);
                      setSelectedIds(new Set([next.id]));
                    }
                  }}
                >
                  Next →
                </button>
                {!activeEntry.isFolder && (
                  <>
                    <a
                      className="action-link"
                      style={{ background: 'var(--accent)', color: '#fff' }}
                      href={api.downloadUrl(activeDrive.id, activeEntry.id)}
                    >
                      ⬇ Download
                    </a>
                    <button
                      type="button"
                      className="secondary"
                      onClick={() => void handleSaveSingleFile(activeEntry, true)}
                    >
                      💾 Save As...
                    </button>
                  </>
                )}
                <button type="button" className="ghost" onClick={() => setQuickLookOpen(false)}>
                  ✕
                </button>
              </div>
            </div>
            <div className="quicklook-stage">{renderPreviewContent(activeEntry, true)}</div>
          </div>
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
    </div>
  );
};
