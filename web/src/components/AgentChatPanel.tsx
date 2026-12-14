import React, { useCallback, useEffect, useState } from 'react';
import { AgentAccessGroup, AgentChatMessage, api, DetectedCLI, Drive, TelegramChatGroup } from '../api';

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

  // New access group form (defaults to Telegram Group!)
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
    <div className="col" style={{ gap: 16 }}>
      <div className="card col" style={{ gap: 10 }}>
        <div className="row" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
          <div>
            <h2 style={{ margin: 0 }}>Local AI Agent Access Groups &amp; Chatbot</h2>
            <p className="muted" style={{ margin: '4px 0 0', fontSize: '0.86rem' }}>
              Grant your locally installed AI CLIs (<code>agy</code>, <code>codex</code>,{' '}
              <code>claude</code>, <code>gemini</code>) read-only access to your{' '}
              <strong>Telegram groups</strong> (messages &amp; photos) or TeleDrive folders.
            </p>
          </div>
          <button onClick={() => setCreating((v) => !v)}>
            {creating ? 'Cancel' : '+ New Access Group'}
          </button>
        </div>

        <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
          {clis.map((c) => (
            <span key={c.id} className={`badge ${c.available ? 'ok' : ''}`}>
              {c.available ? '✓ ' : '✕ '}
              {c.name}
            </span>
          ))}
        </div>

        {creating && (
          <form
            className="card col"
            style={{ background: 'var(--surface-2)', gap: 10 }}
            onSubmit={(e) => void handleCreateGroup(e)}
          >
            <strong>Create Read-Only Access Group</strong>
            <div className="row" style={{ gap: 10, alignItems: 'center' }}>
              <label className="row" style={{ gap: 6 }}>
                Source:
                <select
                  value={sourceType}
                  onChange={(e) => setSourceType(e.target.value as 'telegram_group' | 'drive')}
                >
                  <option value="telegram_group">Telegram Group / Channel (messages &amp; photos)</option>
                  <option value="drive">TeleDrive Folder</option>
                </select>
              </label>
              <input
                type="text"
                placeholder={
                  sourceType === 'telegram_group'
                    ? 'Label (optional — defaults to Telegram group name)'
                    : 'Group name (e.g. eFootball Photos)'
                }
                value={newName}
                onChange={(e) => setNewName(e.target.value)}
                required={sourceType === 'drive'}
                style={{ flex: 1, minWidth: 200 }}
              />
            </div>

            {sourceType === 'telegram_group' ? (
              <div className="row" style={{ gap: 10, alignItems: 'center' }}>
                <label className="row" style={{ gap: 6, flex: 1 }}>
                  Telegram Group:
                  <select
                    value={selectedTgGroupId}
                    onChange={(e) => setSelectedTgGroupId(e.target.value)}
                    style={{ flex: 1, minWidth: 240 }}
                    required
                  >
                    {tgGroups.length === 0 ? (
                      <option value="">
                        {loadingTgGroups ? 'Loading your Telegram groups...' : 'No Telegram groups found'}
                      </option>
                    ) : (
                      tgGroups.map((tg) => (
                        <option key={tg.id} value={tg.id}>
                          {tg.title} ({tg.kind}
                          {tg.username ? ` · @${tg.username}` : ''})
                        </option>
                      ))
                    )}
                  </select>
                </label>
                <button
                  type="button"
                  className="secondary"
                  disabled={loadingTgGroups}
                  onClick={() => void loadTelegramGroups()}
                >
                  {loadingTgGroups ? 'Loading...' : 'Refresh Groups'}
                </button>
              </div>
            ) : (
              <input
                type="text"
                placeholder="Allowed Drive folders (comma-separated, e.g. photos, backups/screenshots — blank = all)"
                value={newPrefixes}
                onChange={(e) => setNewPrefixes(e.target.value)}
              />
            )}

            <div className="row" style={{ gap: 10, alignItems: 'center' }}>
              <label className="row" style={{ gap: 6 }}>
                Media / Files:
                <select
                  value={newFilter}
                  onChange={(e) => setNewFilter(e.target.value as 'all' | 'images' | 'docs')}
                >
                  <option value="images">Images / Photos + Messages</option>
                  <option value="all">All files + Messages</option>
                  <option value="docs">Documents + Messages</option>
                </select>
              </label>
              <label className="row" style={{ gap: 6 }}>
                Max media files:
                <input
                  type="number"
                  min={1}
                  max={200}
                  value={newMaxFiles}
                  onChange={(e) => setNewMaxFiles(Number(e.target.value))}
                  style={{ width: 80 }}
                />
              </label>
              <button type="submit">Create Group</button>
            </div>
          </form>
        )}
      </div>

      <div className="row" style={{ alignItems: 'flex-start', gap: 16 }}>
        {/* Left: Access Groups list */}
        <div className="card col" style={{ width: 290, flexShrink: 0, gap: 8 }}>
          <strong style={{ fontSize: '0.95rem' }}>Access Groups</strong>
          {groups.length === 0 ? (
            <p className="muted" style={{ margin: 0, fontSize: '0.85rem' }}>
              No Access Groups yet. Click <strong>+ New Access Group</strong> to pick one of your
              Telegram groups or Drive folders.
            </p>
          ) : (
            groups.map((g) => {
              const active = g.id === selectedGroupId;
              return (
                <div
                  key={g.id}
                  onClick={() => setSelectedGroupId(g.id)}
                  style={{
                    padding: '10px 12px',
                    borderRadius: 8,
                    cursor: 'pointer',
                    border: active ? '1px solid var(--accent, #3b82f6)' : '1px solid var(--border, #2a3342)',
                    background: active ? 'var(--surface-2)' : 'transparent',
                  }}
                >
                  <div className="row" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
                    <strong>{g.name}</strong>
                    <button
                      type="button"
                      className="ghost"
                      title="Delete group"
                      style={{ padding: '2px 6px', fontSize: '0.78rem' }}
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleDeleteGroup(g.id);
                      }}
                    >
                      ✕
                    </button>
                  </div>
                  <div className="muted" style={{ fontSize: '0.78rem', marginTop: 4 }}>
                    {g.sourceType === 'telegram_group'
                      ? `Telegram: ${g.telegramGroupTitle || g.telegramGroupId}`
                      : `Drive: ${g.prefixes.filter(Boolean).join(', ') || 'All folders'}`}
                  </div>
                  <div className="muted" style={{ fontSize: '0.75rem', marginTop: 2 }}>
                    Filter: {g.fileFilter} · Max {g.maxFiles} files
                  </div>
                </div>
              );
            })
          )}
        </div>

        {/* Right: Chatbot */}
        <div className="card col" style={{ flex: 1, minWidth: 320, gap: 12 }}>
          {!selectedGroup ? (
            <p className="muted" style={{ margin: 0 }}>
              Select or create an Access Group on the left to start chatting with your local AI CLI.
            </p>
          ) : (
            <>
              <div className="row" style={{ justifyContent: 'space-between', alignItems: 'center' }}>
                <div>
                  <strong>{selectedGroup.name}</strong>
                  <span className="muted" style={{ marginLeft: 8, fontSize: '0.82rem' }}>
                    {selectedGroup.sourceType === 'telegram_group'
                      ? `(Telegram group: ${selectedGroup.telegramGroupTitle || selectedGroup.telegramGroupId} · ${selectedGroup.fileFilter})`
                      : `(${selectedGroup.prefixes.filter(Boolean).join(', ') || 'All folders'} · ${selectedGroup.fileFilter})`}
                  </span>
                </div>
                <div className="row" style={{ gap: 8, alignItems: 'center' }}>
                  <label className="row" style={{ gap: 6, fontSize: '0.85rem' }}>
                    CLI:
                    <select
                      value={selectedCli}
                      onChange={(e) => setSelectedCli(e.target.value)}
                      disabled={sending}
                    >
                      {clis.map((c) => (
                        <option key={c.id} value={c.id} disabled={!c.available}>
                          {c.name} {c.available ? '' : '(not installed)'}
                        </option>
                      ))}
                    </select>
                  </label>
                  <button
                    type="button"
                    className="secondary"
                    onClick={() => void handleClearChat()}
                    disabled={sending || messages.length === 0}
                  >
                    Clear
                  </button>
                </div>
              </div>

              {availableClis.length === 0 && (
                <div className="warning">
                  No supported local AI CLI (<code>agy</code>, <code>codex</code>,{' '}
                  <code>claude</code>, <code>gemini</code>) was found in your <code>PATH</code>.
                </div>
              )}

              <div
                className="col"
                style={{
                  gap: 10,
                  minHeight: 280,
                  maxHeight: 480,
                  overflowY: 'auto',
                  padding: 12,
                  borderRadius: 8,
                  background: 'var(--surface-2)',
                }}
              >
                {messages.length === 0 ? (
                  <p className="muted" style={{ margin: 'auto', textAlign: 'center', maxWidth: 440 }}>
                    Ask anything about the messages or photos in <strong>{selectedGroup.name}</strong>.
                    <br />
                    <span style={{ fontSize: '0.82rem' }}>
                      Example: &ldquo;I want to know all eFootball results that I won — check in
                      photos for vanneth or n.&rdquo;
                    </span>
                  </p>
                ) : (
                  messages.map((m) => (
                    <div
                      key={m.id}
                      style={{
                        alignSelf: m.role === 'user' ? 'flex-end' : 'flex-start',
                        maxWidth: '88%',
                        padding: '10px 14px',
                        borderRadius: 10,
                        background:
                          m.role === 'user'
                            ? 'var(--accent, #2563eb)'
                            : 'var(--surface, #161c28)',
                        color: m.role === 'user' ? '#fff' : 'inherit',
                        border: m.role === 'assistant' ? '1px solid var(--border, #2a3342)' : 'none',
                      }}
                    >
                      <div style={{ fontSize: '0.74rem', opacity: 0.78, marginBottom: 4 }}>
                        {m.role === 'user' ? 'You' : `${m.agentCli} CLI`}
                        {m.role === 'assistant' && m.stagedFiles && m.stagedFiles.length > 0
                          ? ` · inspected ${m.stagedFiles.length} file${m.stagedFiles.length === 1 ? '' : 's'}`
                          : ''}
                      </div>
                      <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word', lineHeight: 1.5 }}>
                        {m.content}
                      </div>
                    </div>
                  ))
                )}
                {sending && (
                  <div className="muted" style={{ fontSize: '0.85rem' }}>
                    Exporting messages/photos from {selectedGroup.name} and asking{' '}
                    <code>{selectedCli}</code>...
                  </div>
                )}
              </div>

              <form className="row" style={{ gap: 8 }} onSubmit={(e) => void handleSend(e)}>
                <input
                  type="text"
                  placeholder='Ask your local AI CLI (e.g. "Check all eFootball results I won in photos for vanneth")...'
                  value={prompt}
                  onChange={(e) => setPrompt(e.target.value)}
                  disabled={sending || availableClis.length === 0}
                  style={{ flex: 1 }}
                  required
                />
                <button type="submit" disabled={sending || !prompt.trim() || availableClis.length === 0}>
                  {sending ? 'Thinking...' : 'Ask AI'}
                </button>
              </form>
            </>
          )}
        </div>
      </div>
    </div>
  );
};
