import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { api, BackupFolder, Drive, FileEntry, FileVersion, formatBytes } from '../api';
import {
  IconArchive,
  IconArrowLeft,
  IconAudio,
  IconChevronRight,
  IconCloud,
  IconDownload,
  IconEdit,
  IconExpand,
  IconEye,
  IconFile,
  IconFileText,
  IconFolder,
  IconFolderMove,
  IconFolderPlus,
  IconFolderUp,
  IconGrid,
  IconHome,
  IconImage,
  IconList,
  IconLock,
  IconPanelRight,
  IconRefresh,
  IconRestore,
  IconSave,
  IconSearch,
  IconTrash,
  IconUpload,
  IconVideo,
  IconX,
} from './Icons';

interface Props {
  activeDrive: Drive | null;
  showTrash: boolean;
  uploadTriggerRef: React.MutableRefObject<(() => void) | null>;
  onNotify: (kind: 'ok' | 'err', text: string) => void;
  onRefreshDrives: () => Promise<void>;
}

type PreviewKind = 'image' | 'video' | 'audio' | 'pdf' | 'text' | 'folder' | 'archive' | 'other';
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
  if (/\.(zip|tar|gz|7z|rar)$/.test(name)) return 'archive';
  return 'other';
}

const FileTypeBadge: React.FC<{ entry: FileEntry; size?: 'sm' | 'lg' }> = ({ entry, size = 'sm' }) => {
  const kind = getPreviewKind(entry);
  const iconSize = size === 'lg' ? 22 : 16;
  const icon =
    kind === 'folder' ? (
      <IconFolder size={iconSize} />
    ) : kind === 'image' ? (
      <IconImage size={iconSize} />
    ) : kind === 'video' ? (
      <IconVideo size={iconSize} />
    ) : kind === 'audio' ? (
      <IconAudio size={iconSize} />
    ) : kind === 'pdf' || kind === 'text' ? (
      <IconFileText size={iconSize} />
    ) : kind === 'archive' ? (
      <IconArchive size={iconSize} />
    ) : (
      <IconFile size={iconSize} />
    );

  return <span className={`ft-chip ${kind} ${size === 'lg' ? 'lg' : ''}`}>{icon}</span>;
};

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

  // Easy Move modal + internal drag-and-drop state
  const [moveTargets, setMoveTargets] = useState<FileEntry[]>([]);
  const [moveBrowsePath, setMoveBrowsePath] = useState('');
  const [moveFolders, setMoveFolders] = useState<FileEntry[]>([]);
  const [moveLoading, setMoveLoading] = useState(false);
  const [moveSubmitting, setMoveSubmitting] = useState(false);
  const [moveNewFolderOpen, setMoveNewFolderOpen] = useState(false);
  const [moveNewFolderName, setMoveNewFolderName] = useState('');
  const internalDragIdsRef = useRef<string[]>([]);
  const [dropTargetPath, setDropTargetPath] = useState<string | null>(null);
  const [busyAction, setBusyAction] = useState<{
    kind: 'trash' | 'delete' | 'restore' | 'move';
    label: string;
    done: number;
    total: number;
  } | null>(null);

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
          const nextIdx =
            e.key === 'ArrowRight'
              ? (idx + 1) % sortedFiles.length
              : (idx - 1 + sortedFiles.length) % sortedFiles.length;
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
          onNotify(
            'err',
            `Failed to upload ${item.relativePath || item.file.name}: ${ex instanceof Error ? ex.message : String(ex)}`
          );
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
    if (showTrash || internalDragIdsRef.current.length > 0) return;
    dragCounter.current += 1;
    if (e.dataTransfer.items && e.dataTransfer.items.length > 0) {
      setDragging(true);
    }
  };

  const handleDragLeave = (e: React.DragEvent) => {
    e.preventDefault();
    e.stopPropagation();
    if (internalDragIdsRef.current.length > 0) return;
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
    setDropTargetPath(null);
    if (showTrash || internalDragIdsRef.current.length > 0) {
      internalDragIdsRef.current = [];
      return;
    }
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

  const runTrashItems = async (items: FileEntry[]) => {
    if (!activeDrive || items.length === 0 || busyAction) return;
    let ok = 0;
    let failed = 0;
    const total = items.length;
    setBusyAction({ kind: 'trash', label: `Moving "${items[0].name}" to Trash...`, done: 0, total });
    try {
      for (let i = 0; i < items.length; i++) {
        const f = items[i];
        setBusyAction({ kind: 'trash', label: `Moving "${f.name}" to Trash...`, done: i, total });
        try {
          await api.trashFile(activeDrive.id, f.id);
          ok++;
          setFiles((prev) => prev.filter((x) => x.id !== f.id));
          setSelectedIds((prev) => {
            const next = new Set(prev);
            next.delete(f.id);
            return next;
          });
          setActiveEntry((prev) => (prev?.id === f.id ? null : prev));
        } catch (ex) {
          failed++;
          onNotify('err', `Failed to trash ${f.name}: ${ex instanceof Error ? ex.message : String(ex)}`);
        }
        setBusyAction({ kind: 'trash', label: `Moving "${f.name}" to Trash...`, done: i + 1, total });
      }
      if (ok > 0 && failed === 0) {
        onNotify('ok', `Moved ${ok} item${ok > 1 ? 's' : ''} to Trash`);
      } else if (ok > 0 && failed > 0) {
        onNotify('err', `Moved ${ok} of ${total} items to Trash (${failed} failed)`);
      }
      await loadFiles();
    } finally {
      setBusyAction(null);
    }
  };

  const handleBatchTrash = async () => {
    await runTrashItems(selectedList);
  };

  const runRestoreItems = async (items: FileEntry[]) => {
    if (!activeDrive || items.length === 0 || busyAction) return;
    let ok = 0;
    let failed = 0;
    const total = items.length;
    setBusyAction({ kind: 'restore', label: `Restoring "${items[0].name}"...`, done: 0, total });
    try {
      for (let i = 0; i < items.length; i++) {
        const f = items[i];
        setBusyAction({ kind: 'restore', label: `Restoring "${f.name}"...`, done: i, total });
        try {
          await api.restoreFile(activeDrive.id, f.id);
          ok++;
          setFiles((prev) => prev.filter((x) => x.id !== f.id));
          setSelectedIds((prev) => {
            const next = new Set(prev);
            next.delete(f.id);
            return next;
          });
          setActiveEntry((prev) => (prev?.id === f.id ? null : prev));
        } catch (ex) {
          failed++;
          onNotify('err', `Failed to restore ${f.name}: ${ex instanceof Error ? ex.message : String(ex)}`);
        }
        setBusyAction({ kind: 'restore', label: `Restoring "${f.name}"...`, done: i + 1, total });
      }
      if (ok > 0 && failed === 0) {
        onNotify('ok', `Restored ${ok} item${ok > 1 ? 's' : ''}`);
      } else if (ok > 0 && failed > 0) {
        onNotify('err', `Restored ${ok} of ${total} items (${failed} failed)`);
      }
      await loadFiles();
    } finally {
      setBusyAction(null);
    }
  };

  const handleBatchRestore = async () => {
    await runRestoreItems(selectedList);
  };

  const runDeleteForeverItems = async (items: FileEntry[]) => {
    if (!activeDrive || items.length === 0 || busyAction) return;
    const label = items.length === 1 ? `"${items[0].name}"` : `${items.length} item(s)`;
    if (
      !window.confirm(
        `Permanently delete ${label} from both TeleDrive and your Telegram channel? This cannot be undone.`
      )
    ) {
      return;
    }
    let ok = 0;
    let failed = 0;
    const total = items.length;
    setBusyAction({ kind: 'delete', label: `Deleting "${items[0].name}" permanently...`, done: 0, total });
    try {
      for (let i = 0; i < items.length; i++) {
        const f = items[i];
        setBusyAction({ kind: 'delete', label: `Deleting "${f.name}" permanently...`, done: i, total });
        try {
          await api.permanentDeleteFile(activeDrive.id, f.id);
          ok++;
          setFiles((prev) => prev.filter((x) => x.id !== f.id));
          setSelectedIds((prev) => {
            const next = new Set(prev);
            next.delete(f.id);
            return next;
          });
          setActiveEntry((prev) => (prev?.id === f.id ? null : prev));
        } catch (ex) {
          failed++;
          onNotify('err', `Failed to delete ${f.name}: ${ex instanceof Error ? ex.message : String(ex)}`);
        }
        setBusyAction({ kind: 'delete', label: `Deleting "${f.name}" permanently...`, done: i + 1, total });
      }
      if (ok > 0 && failed === 0) {
        onNotify('ok', `Permanently deleted ${ok} item${ok > 1 ? 's' : ''}`);
      } else if (ok > 0 && failed > 0) {
        onNotify('err', `Deleted ${ok} of ${total} items (${failed} failed)`);
      }
      await loadFiles();
    } finally {
      setBusyAction(null);
    }
  };

  const handleBatchDeleteForever = async () => {
    await runDeleteForeverItems(selectedList);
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
    const raw = renameValue.trim().replace(/^\/+|\/+$/g, '');
    if (!raw) return;
    const nextPath = raw.includes('/')
      ? raw
      : renameTarget.parentPath
      ? `${renameTarget.parentPath}/${raw}`
      : raw;
    try {
      await api.renameFile(activeDrive.id, renameTarget.id, nextPath);
      setRenameTarget(null);
      onNotify('ok', 'Renamed');
      await loadFiles();
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const loadMoveFolders = useCallback(
    async (folderPath: string) => {
      if (!activeDrive) return;
      setMoveLoading(true);
      try {
        const res = await api.listFiles(activeDrive.id, folderPath, false, '');
        const onlyFolders = (res.files || [])
          .filter((entry) => entry.isFolder && !entry.trashed)
          .sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }));
        setMoveFolders(onlyFolders);
      } catch (ex) {
        onNotify('err', ex instanceof Error ? ex.message : String(ex));
      } finally {
        setMoveLoading(false);
      }
    },
    [activeDrive, onNotify]
  );

  const openMoveModal = useCallback(
    (items: FileEntry[]) => {
      if (!items.length) return;
      setMoveTargets(items);
      setMoveBrowsePath(currentPath);
      setMoveNewFolderOpen(false);
      setMoveNewFolderName('');
      void loadMoveFolders(currentPath);
    },
    [currentPath, loadMoveFolders]
  );

  const isInvalidMoveDest = useCallback((items: FileEntry[], destFolder: string) => {
    const cleanDest = destFolder.replace(/^\/+|\/+$/g, '');
    return items.some(
      (item) =>
        item.isFolder && (cleanDest === item.fullPath || cleanDest.startsWith(`${item.fullPath}/`))
    );
  }, []);

  const moveEntriesToFolder = useCallback(
    async (items: FileEntry[], destFolder: string) => {
      if (!activeDrive || !items.length) return;
      const cleanDest = destFolder.replace(/^\/+|\/+$/g, '');
      if (isInvalidMoveDest(items, cleanDest)) {
        onNotify('err', 'Cannot move a folder into itself');
        return;
      }
      setMoveSubmitting(true);
      setBusyAction({ kind: 'move', label: `Moving "${items[0].name}"...`, done: 0, total: items.length });
      let moved = 0;
      try {
        for (let i = 0; i < items.length; i++) {
          const item = items[i];
          setBusyAction({ kind: 'move', label: `Moving "${item.name}"...`, done: i, total: items.length });
          const targetPath = cleanDest ? `${cleanDest}/${item.name}` : item.name;
          if (targetPath === item.fullPath) continue;
          try {
            await api.renameFile(activeDrive.id, item.id, targetPath);
            moved++;
            setFiles((prev) => prev.filter((x) => x.id !== item.id));
          } catch (ex) {
            onNotify('err', `Failed to move ${item.name}: ${ex instanceof Error ? ex.message : String(ex)}`);
          }
          setBusyAction({ kind: 'move', label: `Moving "${item.name}"...`, done: i + 1, total: items.length });
        }
        if (moved > 0) {
          onNotify('ok', `Moved ${moved} item${moved > 1 ? 's' : ''} to /${cleanDest || ''}`);
          setSelectedIds(new Set());
          setActiveEntry(null);
          setMoveTargets([]);
          await loadFiles();
        } else {
          setMoveTargets([]);
        }
      } finally {
        setMoveSubmitting(false);
        setBusyAction(null);
      }
    },
    [activeDrive, isInvalidMoveDest, loadFiles, onNotify]
  );

  const handleMoveModalCreateFolder = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeDrive || !moveNewFolderName.trim()) return;
    const cleanName = moveNewFolderName.trim().replace(/^\/+|\/+$/g, '');
    if (!cleanName) return;
    const full = moveBrowsePath ? `${moveBrowsePath}/${cleanName}` : cleanName;
    try {
      await api.createFolder(activeDrive.id, full);
      setMoveNewFolderName('');
      setMoveNewFolderOpen(false);
      setMoveBrowsePath(full);
      await loadMoveFolders(full);
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const handleItemDragStart = (entry: FileEntry, e: React.DragEvent) => {
    if (showTrash) return;
    const ids = selectedIds.has(entry.id) ? Array.from(selectedIds) : [entry.id];
    internalDragIdsRef.current = ids;
    e.dataTransfer.setData('application/x-teledrive-move', JSON.stringify(ids));
    e.dataTransfer.effectAllowed = 'move';
  };

  const handleItemDragEnd = () => {
    internalDragIdsRef.current = [];
    setDropTargetPath(null);
  };

  const handleFolderDragOver = (destPath: string, e: React.DragEvent) => {
    if (internalDragIdsRef.current.length === 0) return;
    e.preventDefault();
    e.stopPropagation();
    e.dataTransfer.dropEffect = 'move';
    if (dropTargetPath !== destPath) {
      setDropTargetPath(destPath);
    }
  };

  const handleFolderDrop = (destPath: string, e: React.DragEvent) => {
    if (internalDragIdsRef.current.length === 0) return;
    e.preventDefault();
    e.stopPropagation();
    const ids = internalDragIdsRef.current;
    internalDragIdsRef.current = [];
    setDropTargetPath(null);
    const items = sortedFiles.filter((f) => ids.includes(f.id));
    if (items.length > 0) {
      void moveEntriesToFolder(items, destPath);
    }
  };

  const handleRebuild = async () => {
    if (!activeDrive) return;
    try {
      const res = await api.rebuildDrive(activeDrive.id);
      onNotify('ok', `Synced ${res.rebuiltVersions} version(s) from Telegram channel`);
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
    return (
      <div style={{ padding: 24 }}>
        <div className="panel">No drive configured yet.</div>
      </div>
    );
  }

  const renderPreviewContent = (entry: FileEntry, modalMode: boolean) => {
    const kind = getPreviewKind(entry);
    if (kind === 'folder') {
      return (
        <div className="col" style={{ alignItems: 'center', textAlign: 'center', padding: 14 }}>
          <FileTypeBadge entry={entry} size="lg" />
          <strong>{entry.name}</strong>
          <span className="muted">Double-click to open, or download as a zip archive.</span>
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
        <iframe
          className="pdf-frame-full"
          src={`${inlineSrc}#view=FitH`}
          title={entry.name}
        />
      ) : (
        <iframe
          className="pdf-frame-inline"
          src={`${inlineSrc}#toolbar=0&navpanes=0&view=FitH`}
          title={entry.name}
        />
      );
    }
    if (kind === 'text') {
      if (textPreviewLoading) {
        return <span className="muted">Loading text preview...</span>;
      }
      return <pre className="preview-text">{textPreview || '(Empty text file)'}</pre>;
    }
    return (
      <div className="col" style={{ alignItems: 'center', textAlign: 'center', padding: 14 }}>
        <FileTypeBadge entry={entry} size="lg" />
        <span className="muted">{entry.mimeType || 'Binary file'}</span>
      </div>
    );
  };

  return (
    <div
      className="finder-workspace"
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
          <div className="dropzone-dialog">
            <span className="ft-chip folder lg">
              <IconCloud size={22} />
            </span>
            <h2 style={{ margin: 0, fontSize: 17 }}>Drop files or folders to upload</h2>
            <p className="muted" style={{ margin: 0 }}>
              Destination: <code>/{currentPath}</code>
              {activeDrive.encrypted ? ' (end-to-end encrypted)' : ''}
            </p>
          </div>
        </div>
      )}

      {activeDrive.encrypted && !activeDrive.unlocked && (
        <div style={{ padding: '14px 20px', borderBottom: '1px solid var(--border-subtle)', background: 'var(--warn-soft)' }}>
          <div className="row" style={{ justifyContent: 'space-between' }}>
            <div className="row" style={{ gap: 8, color: 'var(--warn)', fontWeight: 500 }}>
              <IconLock size={15} />
              <span>This drive is encrypted and locked. Enter your recovery passphrase to unlock it.</span>
            </div>
            <div className="row">
              <input
                type="password"
                placeholder="Recovery passphrase"
                value={recoverPass}
                onChange={(e) => setRecoverPass(e.target.value)}
              />
              <button type="button" onClick={() => void handleUnlock()}>
                Unlock drive
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Compact Single Toolbar: Back + Breadcrumbs + Search + Actions */}
      <div className="finder-bar">
        <div className="finder-bar-group" style={{ minWidth: 0 }}>
          {!showTrash && (
            <>
              <button
                type="button"
                className="ghost icon-btn"
                onClick={goParentFolder}
                disabled={!currentPath}
                title="Up one folder"
                aria-label="Up one folder"
              >
                <IconArrowLeft size={15} />
              </button>
              <nav className="breadcrumbs" aria-label="Folder path">
                <button
                  type="button"
                  className={`crumb-btn ${currentPath === '' ? 'current' : ''} ${dropTargetPath === '' ? 'drop-target' : ''}`}
                  onClick={() => navigateToFolder('')}
                  onDragOver={(e) => handleFolderDragOver('', e)}
                  onDragLeave={() => setDropTargetPath((p) => (p === '' ? null : p))}
                  onDrop={(e) => handleFolderDrop('', e)}
                >
                  <IconHome size={14} />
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
                        <span className="crumb-sep">
                          <IconChevronRight size={12} />
                        </span>
                        <button
                          type="button"
                          className={`crumb-btn ${isLast ? 'current' : ''} ${dropTargetPath === target ? 'drop-target' : ''}`}
                          onClick={() => navigateToFolder(target)}
                          onDragOver={(e) => handleFolderDragOver(target, e)}
                          onDragLeave={() => setDropTargetPath((p) => (p === target ? null : p))}
                          onDrop={(e) => handleFolderDrop(target, e)}
                        >
                          {seg}
                        </button>
                      </React.Fragment>
                    );
                  })}
              </nav>
            </>
          )}
          {showTrash && (
            <span className="muted">Select items to restore or delete permanently</span>
          )}
          {sortedFiles.length > 0 && (
            <span className="muted tabular" style={{ marginLeft: 4 }}>
              ({sortedFiles.length})
            </span>
          )}
        </div>

        <div className="finder-bar-group">
          <div className="search-field">
            <span className="search-field-icon">
              <IconSearch size={13} />
            </span>
            <input
              type="text"
              placeholder={showTrash ? 'Filter trash...' : 'Search...'}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>

          <div className="segmented" role="group" aria-label="View mode">
            <button
              type="button"
              className={viewMode === 'list' ? 'active' : ''}
              onClick={() => setViewMode('list')}
              title="List view"
              aria-label="List view"
            >
              <IconList size={14} />
            </button>
            <button
              type="button"
              className={viewMode === 'grid' ? 'active' : ''}
              onClick={() => setViewMode('grid')}
              title="Grid view"
              aria-label="Grid view"
            >
              <IconGrid size={14} />
            </button>
          </div>

          <select
            value={`${sortBy}:${sortAsc ? 'asc' : 'desc'}`}
            onChange={(e) => {
              const [k, dir] = e.target.value.split(':');
              setSortBy(k as SortBy);
              setSortAsc(dir === 'asc');
            }}
            aria-label="Sort items"
          >
            <option value="name:asc">Name (A–Z)</option>
            <option value="name:desc">Name (Z–A)</option>
            <option value="date:desc">Newest</option>
            <option value="date:asc">Oldest</option>
            <option value="size:desc">Largest</option>
          </select>

          {!showTrash && (
            <>
              <button type="button" className="secondary" onClick={() => setFolderModalOpen(true)}>
                <IconFolderPlus size={14} />
                Folder
              </button>
              <button
                type="button"
                className="secondary icon-btn"
                onClick={() => folderInputRef.current?.click()}
                title="Upload folder"
                aria-label="Upload folder"
              >
                <IconFolderUp size={15} />
              </button>
              {files.length > 0 && (
                <button
                  type="button"
                  className="secondary icon-btn"
                  onClick={handleDownloadCurrentFolder}
                  title="Download this folder as zip"
                  aria-label="Download folder as zip"
                >
                  <IconDownload size={15} />
                </button>
              )}
            </>
          )}
          <button
            type="button"
            className="secondary icon-btn"
            onClick={() => void handleRebuild()}
            title="Sync index from Telegram channel"
            aria-label="Sync index from Telegram channel"
          >
            <IconRefresh size={14} />
          </button>
          <button
            type="button"
            className={`secondary icon-btn ${inspectorOpen ? '' : 'ghost'}`}
            onClick={() => setInspectorOpen((v) => !v)}
            title={inspectorOpen ? 'Hide inspector' : 'Show inspector'}
            aria-label="Toggle inspector pane"
          >
            <IconPanelRight size={14} />
          </button>
        </div>
      </div>

      {/* Live Action Progress Banner (Trash / Delete / Restore / Move) */}
      {busyAction && (
        <div className={`action-progress-bar ${busyAction.kind === 'delete' || busyAction.kind === 'trash' ? 'danger' : ''}`} role="status" aria-live="polite">
          <div className="row" style={{ gap: 10, minWidth: 0 }}>
            <span className="spinner-sm" aria-hidden="true" />
            <span className="action-progress-label">{busyAction.label}</span>
          </div>
          <div className="row" style={{ gap: 10, flexShrink: 0 }}>
            <span className="tabular muted" style={{ fontSize: 12 }}>
              {busyAction.done} / {busyAction.total}
            </span>
            <div className="action-progress-track">
              <div
                className="action-progress-fill"
                style={{
                  width: `${busyAction.total > 0 ? Math.max(8, Math.round((busyAction.done / busyAction.total) * 100)) : 100}%`,
                }}
              />
            </div>
          </div>
        </div>
      )}

      {/* Multi-Select Batch Bar */}
      {selectedList.length > 0 && (
        <div className="selection-bar">
          <div className="row" style={{ gap: 10 }}>
            <span className="selection-count">{selectedList.length} selected</span>
            <button type="button" className="ghost" onClick={toggleSelectAll}>
              {allSelected ? 'Clear' : `Select all (${sortedFiles.length})`}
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
                  <IconDownload size={14} />
                  {downloadingBatch
                    ? 'Preparing...'
                    : selectedList.length === 1 && !selectedList[0].isFolder
                    ? 'Download'
                    : 'Download zip'}
                </button>
                <button
                  type="button"
                  className="secondary"
                  disabled={downloadingBatch}
                  onClick={() => void handleDownloadSelected(true)}
                >
                  <IconSave size={14} />
                  Save as
                </button>
                <button
                  type="button"
                  className="secondary"
                  onClick={() => openMoveModal(selectedList)}
                >
                  <IconFolderMove size={14} />
                  Move
                </button>
                {selectedList.length === 1 && (
                  <button
                    type="button"
                    className="secondary"
                    onClick={() => {
                      setRenameTarget(selectedList[0]);
                      setRenameValue(selectedList[0].name);
                    }}
                  >
                    <IconEdit size={14} />
                    Rename
                  </button>
                )}
                <button
                  type="button"
                  className="danger"
                  disabled={Boolean(busyAction)}
                  onClick={() => void handleBatchTrash()}
                >
                  <IconTrash size={14} />
                  {busyAction?.kind === 'trash' ? 'Moving to Trash...' : 'Move to Trash'}
                </button>
              </>
            ) : (
              <>
                <button
                  type="button"
                  className="secondary"
                  disabled={Boolean(busyAction)}
                  onClick={() => void handleBatchRestore()}
                >
                  <IconRestore size={14} />
                  {busyAction?.kind === 'restore' ? 'Restoring...' : 'Restore selected'}
                </button>
                <button
                  type="button"
                  className="danger"
                  disabled={Boolean(busyAction)}
                  onClick={() => void handleBatchDeleteForever()}
                >
                  <IconTrash size={14} />
                  {busyAction?.kind === 'delete' ? 'Deleting...' : 'Delete forever'}
                </button>
              </>
            )}
          </div>
        </div>
      )}

      {/* Split Workspace: File List/Grid + Inspector */}
      <div className="finder-body">
        <div className="finder-pane">
          {sortedFiles.length === 0 && !loading ? (
            showTrash ? (
              <div className="empty-state static">
                <span className="ft-chip other lg">
                  <IconTrash size={20} />
                </span>
                <h3>Trash is empty</h3>
                <p>Deleted files stay here until you restore them or remove them permanently.</p>
              </div>
            ) : (
              <div
                className={`empty-state ${dragging ? 'dragging' : ''}`}
                onClick={() => fileInputRef.current?.click()}
              >
                <span className="ft-chip folder lg">
                  <IconUpload size={20} />
                </span>
                <h3>Drop files or folders here</h3>
                <p>
                  Or click to choose files. Up to {formatBytes(activeDrive.maxFileSize)} per Telegram message; larger
                  files split automatically.
                </p>
              </div>
            )
          ) : viewMode === 'grid' ? (
            <div className="finder-grid">
              {sortedFiles.map((f) => {
                const isSel = selectedIds.has(f.id);
                const isImg = !f.isFolder && !f.trashed && getPreviewKind(f) === 'image';
                const isDropTarget = f.isFolder && !showTrash && dropTargetPath === f.fullPath;
                return (
                  <div
                    key={f.id}
                    className={`grid-item ${isSel ? 'selected' : ''} ${isDropTarget ? 'drop-target' : ''}`}
                    draggable={!showTrash}
                    onDragStart={(e) => handleItemDragStart(f, e)}
                    onDragEnd={handleItemDragEnd}
                    onDragOver={f.isFolder && !showTrash ? (e) => handleFolderDragOver(f.fullPath, e) : undefined}
                    onDragLeave={
                      f.isFolder && !showTrash
                        ? () => setDropTargetPath((p) => (p === f.fullPath ? null : p))
                        : undefined
                    }
                    onDrop={f.isFolder && !showTrash ? (e) => handleFolderDrop(f.fullPath, e) : undefined}
                    onClick={(e) => handleRowClick(f, e)}
                    onDoubleClick={() => handleRowDoubleClick(f)}
                  >
                    <input
                      type="checkbox"
                      className="grid-item-check"
                      checked={isSel}
                      onClick={(e) => e.stopPropagation()}
                      onChange={() => {
                        setActiveEntry(f);
                        toggleSelect(f.id);
                      }}
                      aria-label={`Select ${f.name}`}
                    />
                    <div className="grid-thumb-box">
                      {isImg ? (
                        <img
                          src={api.downloadUrl(activeDrive.id, f.id, undefined, true)}
                          alt={f.name}
                          loading="lazy"
                        />
                      ) : (
                        <FileTypeBadge entry={f} size="lg" />
                      )}
                    </div>
                    <div className="grid-item-name" title={f.name}>
                      {search ? f.fullPath : f.name}
                    </div>
                    <div className="grid-item-meta tabular">{f.isFolder ? 'Folder' : formatBytes(f.size)}</div>
                  </div>
                );
              })}
            </div>
          ) : (
            <table className="file-table">
              <thead>
                <tr>
                  <th style={{ width: 42 }}>
                    <input
                      type="checkbox"
                      checked={allSelected}
                      onChange={toggleSelectAll}
                      aria-label="Select all items"
                    />
                  </th>
                  <th>Name</th>
                  <th style={{ width: 108 }}>Size</th>
                  <th style={{ width: 176 }}>Modified</th>
                  <th style={{ width: 148 }}>Actions</th>
                </tr>
              </thead>
              <tbody>
                {sortedFiles.map((f) => {
                  const isSel = selectedIds.has(f.id);
                  const isDropTarget = f.isFolder && !showTrash && dropTargetPath === f.fullPath;
                  return (
                    <tr
                      key={f.id}
                      className={`${isSel ? 'selected' : ''} ${isDropTarget ? 'drop-target' : ''}`.trim()}
                      draggable={!showTrash}
                      onDragStart={(e) => handleItemDragStart(f, e)}
                      onDragEnd={handleItemDragEnd}
                      onDragOver={f.isFolder && !showTrash ? (e) => handleFolderDragOver(f.fullPath, e) : undefined}
                      onDragLeave={
                        f.isFolder && !showTrash
                          ? () => setDropTargetPath((p) => (p === f.fullPath ? null : p))
                          : undefined
                      }
                      onDrop={f.isFolder && !showTrash ? (e) => handleFolderDrop(f.fullPath, e) : undefined}
                      onClick={(e) => handleRowClick(f, e)}
                      onDoubleClick={() => handleRowDoubleClick(f)}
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
                            type="button"
                            className="file-cell-btn"
                            onClick={(e) => {
                              e.stopPropagation();
                              navigateToFolder(f.fullPath);
                              setSearch('');
                            }}
                          >
                            <FileTypeBadge entry={f} />
                            <span className="file-cell-name">{f.name}</span>
                          </button>
                        ) : (
                          <div className="file-cell">
                            <FileTypeBadge entry={f} />
                            <span className="file-cell-name">{search ? f.fullPath : f.name}</span>
                          </div>
                        )}
                      </td>
                      <td className="muted tabular">{f.isFolder ? 'Folder' : formatBytes(f.size)}</td>
                      <td className="muted tabular">{new Date(f.updatedAt).toLocaleString()}</td>
                      <td onClick={(e) => e.stopPropagation()}>
                        <div className="row-actions">
                          {!f.trashed ? (
                            <>
                              {f.isFolder ? (
                                <a
                                  className="btn ghost icon-btn"
                                  href={api.folderDownloadUrl(activeDrive.id, f.fullPath)}
                                  title="Download folder as zip"
                                  aria-label={`Download ${f.name} as zip`}
                                >
                                  <IconDownload size={15} />
                                </a>
                              ) : (
                                <>
                                  <button
                                    type="button"
                                    className="ghost icon-btn"
                                    title="Quick Look"
                                    aria-label={`Preview ${f.name}`}
                                    onClick={() => {
                                      setActiveEntry(f);
                                      setQuickLookOpen(true);
                                    }}
                                  >
                                    <IconEye size={15} />
                                  </button>
                                  <a
                                    className="btn ghost icon-btn"
                                    href={api.downloadUrl(activeDrive.id, f.id)}
                                    title="Download"
                                    aria-label={`Download ${f.name}`}
                                  >
                                    <IconDownload size={15} />
                                  </a>
                                </>
                              )}
                              <button
                                type="button"
                                className="ghost icon-btn"
                                title="Move to folder"
                                aria-label={`Move ${f.name}`}
                                onClick={() => openMoveModal([f])}
                              >
                                <IconFolderMove size={15} />
                              </button>
                              <button
                                type="button"
                                className="ghost icon-btn"
                                title="Rename"
                                aria-label={`Rename ${f.name}`}
                                onClick={() => {
                                  setRenameTarget(f);
                                  setRenameValue(f.name);
                                }}
                              >
                                <IconEdit size={15} />
                              </button>
                            </>
                          ) : (
                            <button
                              type="button"
                              className="secondary"
                              disabled={Boolean(busyAction)}
                              onClick={() => void runRestoreItems([f])}
                            >
                              <IconRestore size={14} />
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
          )}
        </div>

        {/* Right Preview & Metadata Inspector */}
        {inspectorOpen && (
          <aside className="inspector" aria-label="File inspector">
            {!activeEntry ? (
              <div className="col" style={{ gap: 10 }}>
                <div className="inspector-name">Inspector</div>
                <p className="muted" style={{ margin: 0 }}>
                  Select any file or folder to inspect its preview, metadata, and version history. Press{' '}
                  <code>Space</code> for Quick Look.
                </p>
                <div className="sub-panel col" style={{ gap: 6, fontSize: 12.5 }}>
                  <div style={{ fontWeight: 600 }}>Shortcuts</div>
                  <div className="muted">
                    <code>Cmd/Ctrl + A</code> to select all items
                  </div>
                  <div className="muted">
                    <code>Space</code> to open or close Quick Look
                  </div>
                  <div className="muted">Drag folders directly into the list to upload trees</div>
                </div>
              </div>
            ) : (
              <>
                <div className="inspector-head">
                  <div className="row" style={{ gap: 8, minWidth: 0, flexWrap: 'nowrap' }}>
                    <FileTypeBadge entry={activeEntry} />
                    <span className="inspector-name" title={activeEntry.name}>
                      {activeEntry.name}
                    </span>
                  </div>
                  {!activeEntry.isFolder && !activeEntry.trashed && (
                    <button
                      type="button"
                      className="secondary"
                      style={{ padding: '5px 9px', fontSize: 12 }}
                      onClick={() => setQuickLookOpen(true)}
                    >
                      <IconExpand size={13} />
                      Quick Look
                    </button>
                  )}
                </div>

                {!activeEntry.trashed && (
                  <div className="preview-stage">{renderPreviewContent(activeEntry, false)}</div>
                )}

                <div className="meta-list">
                  <div className="meta-row">
                    <span className="meta-key">Path</span>
                    <span className="meta-val mono" title={`/${activeEntry.fullPath}`}>
                      /{activeEntry.fullPath}
                    </span>
                  </div>
                  <div className="meta-row">
                    <span className="meta-key">Size</span>
                    <span className="meta-val tabular">
                      {activeEntry.isFolder ? 'Folder' : formatBytes(activeEntry.size)}
                    </span>
                  </div>
                  <div className="meta-row">
                    <span className="meta-key">Modified</span>
                    <span className="meta-val tabular">{new Date(activeEntry.updatedAt).toLocaleString()}</span>
                  </div>
                </div>

                {!activeEntry.trashed ? (
                  <div className="row" style={{ gap: 8 }}>
                    {activeEntry.isFolder ? (
                      <>
                        <button type="button" onClick={() => navigateToFolder(activeEntry.fullPath)}>
                          Open folder
                        </button>
                        <a
                          className="btn secondary"
                          href={api.folderDownloadUrl(activeDrive.id, activeEntry.fullPath)}
                        >
                          <IconDownload size={14} />
                          Zip
                        </a>
                      </>
                    ) : (
                      <>
                        <a className="btn" href={api.downloadUrl(activeDrive.id, activeEntry.id)}>
                          <IconDownload size={14} />
                          Download
                        </a>
                        <button
                          type="button"
                          className="secondary"
                          disabled={downloadingBatch}
                          onClick={() => void handleSaveSingleFile(activeEntry, true)}
                        >
                          <IconSave size={14} />
                          Save as
                        </button>
                      </>
                    )}
                    <button
                      type="button"
                      className="secondary"
                      onClick={() => openMoveModal([activeEntry])}
                    >
                      <IconFolderMove size={14} />
                      Move
                    </button>
                    <button
                      type="button"
                      className="secondary"
                      onClick={() => {
                        setRenameTarget(activeEntry);
                        setRenameValue(activeEntry.name);
                      }}
                    >
                      Rename
                    </button>
                    <button
                      type="button"
                      className="danger-ghost"
                      disabled={Boolean(busyAction)}
                      onClick={() => void runTrashItems([activeEntry])}
                    >
                      {busyAction?.kind === 'trash' ? 'Trashing...' : 'Trash'}
                    </button>
                  </div>
                ) : (
                  <div className="row" style={{ gap: 8 }}>
                    <button
                      type="button"
                      className="secondary"
                      disabled={Boolean(busyAction)}
                      onClick={() => void runRestoreItems([activeEntry])}
                    >
                      <IconRestore size={14} />
                      {busyAction?.kind === 'restore' ? 'Restoring...' : 'Restore'}
                    </button>
                    <button
                      type="button"
                      className="danger"
                      disabled={Boolean(busyAction)}
                      onClick={() => void runDeleteForeverItems([activeEntry])}
                    >
                      <IconTrash size={14} />
                      {busyAction?.kind === 'delete' ? 'Deleting...' : 'Delete forever'}
                    </button>
                  </div>
                )}

                {!activeEntry.isFolder && versions.length > 0 && (
                  <div className="col" style={{ gap: 8, paddingTop: 10, borderTop: '1px solid var(--border-subtle)' }}>
                    <div style={{ fontSize: 13, fontWeight: 600 }}>Version history ({versions.length})</div>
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
                          placeholder="Restore filename inside folder"
                          value={restoreDest}
                          onChange={(e) => setRestoreDest(e.target.value)}
                        />
                      </div>
                    )}
                    {versions.map((v) => (
                      <div key={v.id} className="version-card">
                        <div className="row" style={{ justifyContent: 'space-between' }}>
                          <strong style={{ fontSize: 13 }}>v{v.versionNum}</strong>
                          <span className={`badge ${v.encrypted ? 'ok' : ''}`}>
                            {v.encrypted ? 'Encrypted' : 'Standard'}
                          </span>
                        </div>
                        <div className="muted tabular" style={{ fontSize: 12 }}>
                          {formatBytes(v.size)} — {new Date(v.createdAt).toLocaleString()}
                        </div>
                        <div className="row" style={{ gap: 6, marginTop: 2 }}>
                          <a
                            className="btn secondary"
                            style={{ padding: '5px 9px', fontSize: 12 }}
                            href={api.downloadUrl(activeDrive.id, activeEntry.id, v.id)}
                          >
                            <IconDownload size={13} />
                            Download v{v.versionNum}
                          </a>
                          {backupFolders.length > 0 && (
                            <button
                              type="button"
                              className="secondary"
                              style={{ padding: '5px 9px', fontSize: 12 }}
                              onClick={async () => {
                                try {
                                  const r = await api.restoreVersionToFolder(restoreFolderId, v.id, restoreDest);
                                  onNotify('ok', `Restored v${v.versionNum} to ${r.restoredPath}`);
                                } catch (ex) {
                                  onNotify('err', ex instanceof Error ? ex.message : String(ex));
                                }
                              }}
                            >
                              Restore to folder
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

      {/* Quick Look Modal */}
      {quickLookOpen && activeEntry && (
        <div className="modal-backdrop" onClick={() => setQuickLookOpen(false)}>
          <div className="quicklook-modal" onClick={(e) => e.stopPropagation()}>
            <div className="row" style={{ justifyContent: 'space-between' }}>
              <div className="row" style={{ gap: 10 }}>
                <FileTypeBadge entry={activeEntry} />
                <div>
                  <div style={{ fontWeight: 600, fontSize: 14 }}>{activeEntry.name}</div>
                  <div className="muted tabular" style={{ fontSize: 12 }}>
                    {activeEntry.isFolder ? 'Folder' : formatBytes(activeEntry.size)}
                  </div>
                </div>
              </div>
              <div className="row" style={{ gap: 6 }}>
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
                  Previous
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
                  Next
                </button>
                {!activeEntry.isFolder && (
                  <>
                    {getPreviewKind(activeEntry) === 'pdf' && (
                      <a
                        className="btn secondary"
                        href={api.downloadUrl(activeDrive.id, activeEntry.id, undefined, true)}
                        target="_blank"
                        rel="noreferrer"
                      >
                        <IconExpand size={13} />
                        Open tab
                      </a>
                    )}
                    <a className="btn" href={api.downloadUrl(activeDrive.id, activeEntry.id)}>
                      <IconDownload size={14} />
                      Download
                    </a>
                    <button
                      type="button"
                      className="secondary"
                      onClick={() => void handleSaveSingleFile(activeEntry, true)}
                    >
                      <IconSave size={14} />
                      Save as
                    </button>
                  </>
                )}
                <button
                  type="button"
                  className="ghost icon-btn"
                  aria-label="Close Quick Look"
                  onClick={() => setQuickLookOpen(false)}
                >
                  <IconX size={16} />
                </button>
              </div>
            </div>
            <div className="quicklook-stage">{renderPreviewContent(activeEntry, true)}</div>
          </div>
        </div>
      )}

      {/* New Folder Modal */}
      {folderModalOpen && (
        <div className="modal-backdrop" onClick={() => setFolderModalOpen(false)}>
          <form
            className="modal-dialog"
            onClick={(e) => e.stopPropagation()}
            onSubmit={(e) => void handleCreateFolder(e)}
          >
            <h3>Create new folder</h3>
            <div className="muted">
              Location: <code>/{currentPath}</code>
            </div>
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
              <button type="submit">Create folder</button>
            </div>
          </form>
        </div>
      )}

      {/* Rename Modal */}
      {renameTarget && (
        <div className="modal-backdrop" onClick={() => setRenameTarget(null)}>
          <form
            className="modal-dialog"
            onClick={(e) => e.stopPropagation()}
            onSubmit={(e) => void handleRenameSubmit(e)}
          >
            <h3>Rename {renameTarget.isFolder ? 'folder' : 'file'}</h3>
            <div className="muted">
              Location: <code>/{renameTarget.parentPath}</code>
            </div>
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
              <button type="submit">Rename</button>
            </div>
          </form>
        </div>
      )}

      {/* Move To Folder Modal */}
      {moveTargets.length > 0 && (
        <div className="modal-backdrop" onClick={() => !moveSubmitting && setMoveTargets([])}>
          <div className="modal-dialog move-modal" onClick={(e) => e.stopPropagation()}>
            <h3>
              Move{' '}
              {moveTargets.length === 1
                ? `"${moveTargets[0].name}"`
                : `${moveTargets.length} items`}
            </h3>
            <div className="move-picker-bar">
              <div className="row" style={{ gap: 4, minWidth: 0, flexWrap: 'wrap' }}>
                <button
                  type="button"
                  className="ghost icon-btn"
                  disabled={!moveBrowsePath}
                  title="Up one folder"
                  onClick={() => {
                    const parts = moveBrowsePath.split('/').filter(Boolean);
                    parts.pop();
                    const next = parts.join('/');
                    setMoveBrowsePath(next);
                    void loadMoveFolders(next);
                  }}
                >
                  <IconArrowLeft size={14} />
                </button>
                <button
                  type="button"
                  className={`crumb-btn ${moveBrowsePath === '' ? 'current' : ''}`}
                  onClick={() => {
                    setMoveBrowsePath('');
                    void loadMoveFolders('');
                  }}
                >
                  <IconHome size={13} />
                  Home
                </button>
                {moveBrowsePath
                  .split('/')
                  .filter(Boolean)
                  .map((seg, idx, arr) => {
                    const target = arr.slice(0, idx + 1).join('/');
                    const isLast = idx === arr.length - 1;
                    return (
                      <React.Fragment key={target}>
                        <span className="crumb-sep">
                          <IconChevronRight size={11} />
                        </span>
                        <button
                          type="button"
                          className={`crumb-btn ${isLast ? 'current' : ''}`}
                          onClick={() => {
                            setMoveBrowsePath(target);
                            void loadMoveFolders(target);
                          }}
                        >
                          {seg}
                        </button>
                      </React.Fragment>
                    );
                  })}
              </div>
              <button
                type="button"
                className="ghost icon-btn"
                title="Create new folder here"
                onClick={() => setMoveNewFolderOpen((v) => !v)}
              >
                <IconFolderPlus size={15} />
              </button>
            </div>

            {moveNewFolderOpen && (
              <form className="row" style={{ gap: 8 }} onSubmit={(e) => void handleMoveModalCreateFolder(e)}>
                <input
                  type="text"
                  autoFocus
                  placeholder="New folder name"
                  value={moveNewFolderName}
                  onChange={(e) => setMoveNewFolderName(e.target.value)}
                  style={{ flex: 1 }}
                  required
                />
                <button type="submit" className="secondary">
                  Create
                </button>
              </form>
            )}

            <div className="move-picker-list">
              {moveLoading ? (
                <div className="move-picker-empty">Loading folders...</div>
              ) : moveFolders.length === 0 ? (
                <div className="move-picker-empty">No subfolders here. Click "Move here" to place items in /{moveBrowsePath}.</div>
              ) : (
                moveFolders.map((folder) => {
                  const disabled = isInvalidMoveDest(moveTargets, folder.fullPath);
                  return (
                    <button
                      key={folder.id}
                      type="button"
                      className="move-picker-row"
                      disabled={disabled}
                      onClick={() => {
                        setMoveBrowsePath(folder.fullPath);
                        void loadMoveFolders(folder.fullPath);
                      }}
                    >
                      <span className="row" style={{ gap: 8, minWidth: 0 }}>
                        <IconFolder size={15} />
                        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {folder.name}
                        </span>
                      </span>
                      <IconChevronRight size={13} />
                    </button>
                  );
                })
              )}
            </div>

            <div className="row" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
              <span className="muted" style={{ fontSize: 12 }}>
                Destination: <code>/{moveBrowsePath}</code>
              </span>
              <div className="row" style={{ gap: 8 }}>
                <button
                  type="button"
                  className="secondary"
                  disabled={moveSubmitting}
                  onClick={() => setMoveTargets([])}
                >
                  Cancel
                </button>
                <button
                  type="button"
                  disabled={moveSubmitting || isInvalidMoveDest(moveTargets, moveBrowsePath)}
                  onClick={() => void moveEntriesToFolder(moveTargets, moveBrowsePath)}
                >
                  <IconFolderMove size={14} />
                  {moveSubmitting ? 'Moving...' : 'Move here'}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
