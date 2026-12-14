import React, { useCallback, useEffect, useState } from 'react';
import { AgentAccessGroup, AgentChatMessage, api, DetectedCLI, Drive, TelegramChatGroup } from '../api';
import { IconCheck, IconPlus, IconRefresh, IconSend, IconSparkles, IconTerminal, IconTrash, IconX } from './Icons';

interface AgentChatPanelProps {
  activeDrive: Drive | null;
  onNotify: (kind: 'ok' | 'err', text: string) => void;
}

export const AgentChatPanel: React.FC<AgentChatPanelProps> = ({ activeDrive, onNotify }) => {
  const [clis, setClis] = useState<DetectedCLI[]>([]);
  const [selectedCli, setSelectedCli] = useState('agy');
  const [groups, setGroups] = useState<AgentAccessGroup[]>([]);
  const [tgGroups, setTgGroups] = useState<TelegramChatGroup[]>([]);
  const [loadingTgGroups, setLoadingTgGroups] = useState(false);
  const [selectedGroupId, setSelectedGroupId] = useState('');
  const [messages, setMessages] = useState<AgentChatMessage[]>([]);
  const [prompt, setPrompt] = useState('');
  const [sending, setSending] = useState(false);

  const [creating, setCreating] = useState(false);
  const [sourceType, setSourceType] = useState<'telegram_group' | 'drive'>('telegram_group');
  const [selectedTgGroupId, setSelectedTgGroupId] = useState('');
  const [newName, setNewName] = useState('');
  const [newPrefixes, setNewPrefixes] = useState('');
  const [newFilter, setNewFilter] = useState<'all' | 'images' | 'docs'>('images');
  const [newMaxFiles, setNewMaxFiles] = useState(50);

  const loadMeta = useCallback(async () => {
    try {
      const [cliRes, grpRes] = await Promise.all([
        api.listAgentCLIs(),
        api.listAgentGroups(activeDrive?.id),
      ]);
      const detected = cliRes.clis || [];
      setClis(detected);
      const firstAvail = detected.find((c) => c.available);
      if (firstAvail) {
        setSelectedCli((prev) => (detected.some((c) => c.id === prev && c.available) ? prev : firstAvail.id));
      }
      const list = grpRes.groups || [];
      setGroups(list);
      if (list.length > 0) {
        setSelectedGroupId((prev) => (list.some((g) => g.id === prev) ? prev : list[0].id));
      } else {
        setSelectedGroupId('');
      }
    } catch (e) {
      onNotify('err', e instanceof Error ? e.message : String(e));
    }
  }, [activeDrive?.id, onNotify]);

  const loadTelegramGroups = useCallback(async () => {
    setLoadingTgGroups(true);
    try {
      const res = await api.listTelegramGroups();
      const list = res.groups || [];
      setTgGroups(list);
      if (list.length > 0 && !selectedTgGroupId) {
        setSelectedTgGroupId(list[0].id);
      }
    } catch (e) {
      onNotify('err', e instanceof Error ? e.message : String(e));
    } finally {
      setLoadingTgGroups(false);
    }
  }, [onNotify, selectedTgGroupId]);

  useEffect(() => {
    void loadMeta();
  }, [loadMeta]);

  useEffect(() => {
    if (creating && sourceType === 'telegram_group' && tgGroups.length === 0) {
      void loadTelegramGroups();
    }
  }, [creating, sourceType, tgGroups.length, loadTelegramGroups]);

  const loadMessages = useCallback(async () => {
    if (!selectedGroupId) {
      setMessages([]);
      return;
    }
    try {
      const res = await api.listAgentMessages(selectedGroupId);
      setMessages(res.messages || []);
    } catch (e) {
      onNotify('err', e instanceof Error ? e.message : String(e));
    }
  }, [selectedGroupId, onNotify]);

  useEffect(() => {
    void loadMessages();
  }, [loadMessages]);

  const handleCreateGroup = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeDrive) {
      onNotify('err', 'Select or create a drive first');
      return;
    }
    const chosenTg = tgGroups.find((g) => g.id === selectedTgGroupId);
    const effectiveName = newName.trim() || chosenTg?.title || '';
    if (!effectiveName) {
      onNotify('err', 'Enter a group name or select a Telegram group');
      return;
    }
    if (sourceType === 'telegram_group' && !selectedTgGroupId) {
      onNotify('err', 'Select a Telegram group first');
      return;
    }
    const prefixes = newPrefixes
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    try {
      const res = await api.createAgentGroup({
        driveId: activeDrive.id,
        name: effectiveName,
        sourceType,
        telegramGroupId: sourceType === 'telegram_group' ? selectedTgGroupId : '',
        telegramGroupTitle: sourceType === 'telegram_group' ? chosenTg?.title || '' : '',
        prefixes: sourceType === 'drive' ? prefixes : [],
        fileFilter: newFilter,
        maxFiles: newMaxFiles,
      });
      setNewName('');
      setNewPrefixes('');
      setCreating(false);
      onNotify('ok', `Created access group "${res.group.name}"`);
      await loadMeta();
      setSelectedGroupId(res.group.id);
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const handleDeleteGroup = async (id: string) => {
    if (!window.confirm('Delete this Access Group and its chat history?')) return;
    try {
      await api.deleteAgentGroup(id);
      onNotify('ok', 'Access group deleted');
      await loadMeta();
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const handleSend = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedGroupId || !prompt.trim() || sending) return;
    setSending(true);
    try {
      const res = await api.sendAgentPrompt(selectedGroupId, selectedCli, prompt.trim());
      setPrompt('');
      setMessages((prev) => [...prev, res.userMessage, res.assistantMessage]);
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    } finally {
      setSending(false);
    }
  };

  const handleClearChat = async () => {
    if (!selectedGroupId) return;
    try {
      await api.clearAgentMessages(selectedGroupId);
      setMessages([]);
      onNotify('ok', 'Chat history cleared');
    } catch (ex) {
      onNotify('err', ex instanceof Error ? ex.message : String(ex));
    }
  };

  const selectedGroup = groups.find((g) => g.id === selectedGroupId) || null;
  const availableClis = clis.filter((c) => c.available);

  return (
    <div className="chat-layout">
      {/* Left Rail: Access Groups + Detected CLIs */}
      <aside className="chat-rail">
        <div className="chat-rail-head">
          <strong style={{ fontSize: 13.5 }}>Access groups</strong>
          <button type="button" style={{ padding: '6px 10px', fontSize: 12 }} onClick={() => setCreating(true)}>
            <IconPlus size={13} />
            New
          </button>
        </div>

        <div className="chat-rail-list">
          {groups.length === 0 ? (
            <div className="sub-panel col" style={{ gap: 6, margin: 4 }}>
              <strong style={{ fontSize: 13 }}>No access groups yet</strong>
              <p className="muted" style={{ margin: 0, fontSize: 12.5 }}>
                Grant local AI CLIs read-only access to a Telegram group or TeleDrive folder.
              </p>
            </div>
          ) : (
            groups.map((g) => {
              const active = g.id === selectedGroupId;
              return (
                <div
                  key={g.id}
                  className={`group-item ${active ? 'active' : ''}`}
                  onClick={() => setSelectedGroupId(g.id)}
                >
                  <div className="row" style={{ justifyContent: 'space-between', flexWrap: 'nowrap' }}>
                    <strong style={{ fontSize: 13.5, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                      {g.name}
                    </strong>
                    <button
                      type="button"
                      className="ghost icon-btn"
                      style={{ width: 24, height: 24, padding: 2 }}
                      title="Delete group"
                      aria-label={`Delete ${g.name}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleDeleteGroup(g.id);
                      }}
                    >
                      <IconX size={13} />
                    </button>
                  </div>
                  <div className="muted" style={{ fontSize: 12, marginTop: 3 }}>
                    {g.sourceType === 'telegram_group'
                      ? `Telegram: ${g.telegramGroupTitle || g.telegramGroupId}`
                      : `Drive: ${g.prefixes.filter(Boolean).join(', ') || 'All folders'}`}
                  </div>
                  <div className="muted" style={{ fontSize: 11.5, marginTop: 2 }}>
                    {g.fileFilter} filter, up to {g.maxFiles} files
                  </div>
                </div>
              );
            })
          )}
        </div>

        <div style={{ padding: '12px 14px', borderTop: '1px solid var(--border-subtle)' }}>
          <div className="muted" style={{ fontSize: 11.5, fontWeight: 600, marginBottom: 6 }}>
            Detected local CLIs
          </div>
          <div className="row" style={{ gap: 6 }}>
            {clis.map((c) => (
              <span key={c.id} className={`badge ${c.available ? 'ok' : ''}`} style={{ fontSize: 11.5 }}>
                {c.available ? <IconCheck size={11} /> : <IconX size={11} />}
                {c.name}
              </span>
            ))}
          </div>
        </div>
      </aside>

      {/* Main Chat Pane */}
      <section className="chat-main">
        {!selectedGroup ? (
          <div className="chat-stream" style={{ justifyContent: 'center', alignItems: 'center' }}>
            <div className="empty-state static" style={{ margin: 0 }}>
              <span className="ft-chip folder lg">
                <IconSparkles size={20} />
              </span>
              <h3>Local AI Assistant</h3>
              <p>
                Select an access group on the left, or create one to ask local CLIs (<code>agy</code>,{' '}
                <code>codex</code>, <code>claude</code>, <code>gemini</code>) about your Telegram groups or Drive
                folders.
              </p>
              <button type="button" onClick={() => setCreating(true)}>
                <IconPlus size={14} />
                Create access group
              </button>
            </div>
          </div>
        ) : (
          <>
            <div className="chat-main-head">
              <div>
                <div style={{ fontWeight: 600, fontSize: 14.5 }}>{selectedGroup.name}</div>
                <div className="muted" style={{ fontSize: 12 }}>
                  {selectedGroup.sourceType === 'telegram_group'
                    ? `Telegram group: ${selectedGroup.telegramGroupTitle || selectedGroup.telegramGroupId}`
                    : `Drive folders: ${selectedGroup.prefixes.filter(Boolean).join(', ') || 'All folders'}`}{' '}
                  ({selectedGroup.fileFilter})
                </div>
              </div>
              <div className="row" style={{ gap: 8 }}>
                <div className="row" style={{ gap: 6 }}>
                  <IconTerminal size={14} className="muted" />
                  <select
                    value={selectedCli}
                    onChange={(e) => setSelectedCli(e.target.value)}
                    disabled={sending}
                    aria-label="Local AI CLI"
                  >
                    {clis.map((c) => (
                      <option key={c.id} value={c.id} disabled={!c.available}>
                        {c.name} {c.available ? '' : '(not installed)'}
                      </option>
                    ))}
                  </select>
                </div>
                <button
                  type="button"
                  className="secondary"
                  onClick={() => void handleClearChat()}
                  disabled={sending || messages.length === 0}
                >
                  <IconTrash size={14} />
                  Clear
                </button>
              </div>
            </div>

            {availableClis.length === 0 && (
              <div style={{ padding: '12px 20px 0' }}>
                <div className="warning">
                  No supported local AI CLI (<code>agy</code>, <code>codex</code>, <code>claude</code>,{' '}
                  <code>gemini</code>) was found in your <code>PATH</code>.
                </div>
              </div>
            )}

            <div className="chat-stream">
              {messages.length === 0 ? (
                <div className="empty-state static" style={{ margin: 'auto' }}>
                  <span className="ft-chip folder lg">
                    <IconSparkles size={20} />
                  </span>
                  <h3>Ask about {selectedGroup.name}</h3>
                  <p>
                    Example: &ldquo;Check all eFootball results I won in photos for vanneth.&rdquo;
                  </p>
                </div>
              ) : (
                messages.map((m) => (
                  <div key={m.id} className={`chat-bubble ${m.role}`}>
                    <div className="chat-bubble-meta">
                      {m.role === 'user' ? 'You' : `${m.agentCli} CLI`}
                      {m.role === 'assistant' && m.stagedFiles && m.stagedFiles.length > 0
                        ? ` — inspected ${m.stagedFiles.length} file${m.stagedFiles.length === 1 ? '' : 's'}`
                        : ''}
                    </div>
                    <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{m.content}</div>
                  </div>
                ))
              )}
              {sending && (
                <div className="chat-bubble assistant">
                  <span className="muted">
                    Exporting messages and media from {selectedGroup.name} and asking <code>{selectedCli}</code>...
                  </span>
                </div>
              )}
            </div>

            <form className="chat-composer" onSubmit={(e) => void handleSend(e)}>
              <input
                type="text"
                placeholder={`Ask ${selectedCli} about ${selectedGroup.name}...`}
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
                disabled={sending || availableClis.length === 0}
                required
              />
              <button type="submit" disabled={sending || !prompt.trim() || availableClis.length === 0}>
                <IconSend size={14} />
                {sending ? 'Thinking...' : 'Ask AI'}
              </button>
            </form>
          </>
        )}
      </section>

      {/* Create Access Group Modal */}
      {creating && (
        <div className="modal-backdrop" onClick={() => setCreating(false)}>
          <form
            className="modal-dialog"
            style={{ width: 'min(520px, 100%)' }}
            onClick={(e) => e.stopPropagation()}
            onSubmit={(e) => void handleCreateGroup(e)}
          >
            <div className="row" style={{ justifyContent: 'space-between' }}>
              <h3>New read-only access group</h3>
              <button
                type="button"
                className="ghost icon-btn"
                aria-label="Close"
                onClick={() => setCreating(false)}
              >
                <IconX size={16} />
              </button>
            </div>

            <label className="field-label">
              Source
              <select
                value={sourceType}
                onChange={(e) => setSourceType(e.target.value as 'telegram_group' | 'drive')}
              >
                <option value="telegram_group">Telegram group or channel (messages &amp; photos)</option>
                <option value="drive">TeleDrive folder</option>
              </select>
            </label>

            {sourceType === 'telegram_group' ? (
              <div className="col" style={{ gap: 6 }}>
                <label className="field-label">
                  Telegram group
                  <div className="row">
                    <select
                      value={selectedTgGroupId}
                      onChange={(e) => setSelectedTgGroupId(e.target.value)}
                      style={{ flex: 1 }}
                      required
                    >
                      {tgGroups.length === 0 ? (
                        <option value="">
                          {loadingTgGroups ? 'Loading Telegram groups...' : 'No Telegram groups found'}
                        </option>
                      ) : (
                        tgGroups.map((tg) => (
                          <option key={tg.id} value={tg.id}>
                            {tg.title} ({tg.kind}
                            {tg.username ? `, @${tg.username}` : ''})
                          </option>
                        ))
                      )}
                    </select>
                    <button
                      type="button"
                      className="secondary icon-btn"
                      disabled={loadingTgGroups}
                      onClick={() => void loadTelegramGroups()}
                      title="Refresh Telegram groups"
                    >
                      <IconRefresh size={14} />
                    </button>
                  </div>
                </label>
              </div>
            ) : (
              <label className="field-label">
                Allowed Drive folders (comma-separated, blank for all)
                <input
                  type="text"
                  placeholder="photos, backups/screenshots"
                  value={newPrefixes}
                  onChange={(e) => setNewPrefixes(e.target.value)}
                />
              </label>
            )}

            <label className="field-label">
              Display label
              <input
                type="text"
                placeholder={
                  sourceType === 'telegram_group'
                    ? 'Optional — defaults to Telegram group name'
                    : 'e.g. Project Photos'
                }
                value={newName}
                onChange={(e) => setNewName(e.target.value)}
                required={sourceType === 'drive'}
              />
            </label>

            <div className="form-grid-2">
              <label className="field-label">
                Media filter
                <select
                  value={newFilter}
                  onChange={(e) => setNewFilter(e.target.value as 'all' | 'images' | 'docs')}
                >
                  <option value="images">Images &amp; messages</option>
                  <option value="all">All files &amp; messages</option>
                  <option value="docs">Documents &amp; messages</option>
                </select>
              </label>
              <label className="field-label">
                Max media files
                <input
                  type="number"
                  min={1}
                  max={200}
                  value={newMaxFiles}
                  onChange={(e) => setNewMaxFiles(Number(e.target.value))}
                />
              </label>
            </div>

            <div className="row" style={{ justifyContent: 'flex-end', marginTop: 4 }}>
              <button type="button" className="secondary" onClick={() => setCreating(false)}>
                Cancel
              </button>
              <button type="submit">Create group</button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
};
