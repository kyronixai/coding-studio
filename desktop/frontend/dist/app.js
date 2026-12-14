const state = {
  authenticated: false,
  hasKyronixKey: false,
  user: null,
  activeSessionId: null,
  activeWorkspace: '',
  workspaces: [],
  conversations: [],
  streaming: false,
  abortController: null,
  localStreamUrl: '',
  selectedProvider: 'groq',
  selectedModel: 'openai/gpt-oss-20b',
  workspaceFiles: [],
  composer: null,
};

const MODEL_PROVIDERS = [
  {
    id: 'groq',
    name: 'Groq',
    logo: '<img src="/icons/groq.svg" class="provider-logo-img" alt="Groq" />',
    models: [
      { id: 'openai/gpt-oss-20b', label: 'openai/gpt-oss-20b' },
      { id: 'openai/gpt-oss-120b', label: 'openai/gpt-oss-120b' },
      { id: 'qwen/qwen3.8-27b', label: 'qwen/qwen3.8-27b' },
      { id: 'llama-3.3-70b-versatile', label: 'llama-3.3-70b-versatile' },
      { id: 'llama-3.1-8b-instant', label: 'llama-3.1-8b-instant' },
    ],
  },
  {
    id: 'openai',
    name: 'OpenAI',
    logo: '<img src="/icons/openai.svg" class="provider-logo-img" alt="OpenAI" />',
    models: [
      { id: 'gpt-5.4', label: 'gpt-5.4' },
      { id: 'gpt-5.4-mini', label: 'gpt-5.4-mini' },
      { id: 'gpt-4o', label: 'gpt-4o' },
      { id: 'gpt-4o-mini', label: 'gpt-4o-mini' },
    ],
  },
  {
    id: 'anthropic',
    name: 'Anthropic',
    logo: '<img src="/icons/anthropic.svg" class="provider-logo-img" alt="Anthropic" />',
    models: [
      { id: 'claude-sonnet-5-5', label: 'claude-sonnet-5-5' },
      { id: 'claude-opus-5-5', label: 'claude-opus-5-5' },
      { id: 'claude-haiku-5-5', label: 'claude-haiku-5-5' },
      { id: 'claude-fable-5-2', label: 'claude-fable-5-2' },
    ],
  },
  {
    id: 'gemini',
    name: 'Google Gemini',
    logo: '<img src="/icons/gemini.svg" class="provider-logo-img" alt="Google Gemini" />',
    models: [
      { id: 'gemini-4-hydrogen', label: 'gemini-4-hydrogen' },
      { id: 'gemini-4-argon', label: 'gemini-4-argon' },
      { id: 'gemini-4-neon', label: 'gemini-4-neon' },
      { id: 'gemini-4-carbon', label: 'gemini-4-carbon' },
      { id: 'gemini-3.8-flash', label: 'gemini-3.8-flash' },
      { id: 'gemini-flash-latest', label: 'gemini-flash-latest' },
      { id: 'gemini-pro-latest', label: 'gemini-pro-latest' },
    ],
  },
  {
    id: 'xai',
    name: 'xAI',
    logo: '<img src="/icons/xai.svg" class="provider-logo-img" alt="xAI" />',
    models: [
      { id: 'grok-4.7', label: 'grok-4.7' },
      { id: 'grok-4.20', label: 'grok-4.20' },
      { id: 'latest', label: 'latest' },
    ],
  },
  {
    id: 'mistral',
    name: 'Mistral',
    logo: '<img src="/icons/mistral.svg" class="provider-logo-img" alt="Mistral" />',
    models: [
      { id: 'mistral-large-4', label: 'mistral-large-4' },
      { id: 'mistral-small-4', label: 'mistral-small-4' },
      { id: 'codestral', label: 'codestral' },
      { id: 'mistral-code-latest', label: 'mistral-code-latest' },
    ],
  },
  {
    id: 'deepseek',
    name: 'DeepSeek',
    logo: '<img src="/icons/deepseek.svg" class="provider-logo-img" alt="DeepSeek" />',
    models: [
      { id: 'deepseek-flash', label: 'deepseek-flash' },
      { id: 'deepseek-v4-pro', label: 'deepseek-v4-pro' },
    ],
  },
  {
    id: 'together',
    name: 'Together AI',
    logo: '<img src="/icons/together.svg" class="provider-logo-img" alt="Together AI" />',
    models: [
      { id: 'deepseek-ai/DeepSeek-V4.1-Flash', label: 'DeepSeek-V4.1-Flash' },
      { id: 'Qwen/Qwen3-Coder-480B-A35B-Instruct', label: 'Qwen3-Coder-480B-A35B-Instruct' },
      { id: 'Qwen/Qwen3.7-Max', label: 'Qwen3.7-Max' },
      { id: 'meta-llama/Llama-3.3-70B-Instruct', label: 'Llama-3.3-70B-Instruct' },
    ],
  },
];

const el = (id) => document.getElementById(id);

async function api(path, opts = {}) {
  const res = await fetch(path, {
    headers: { 'Content-Type': 'application/json' },
    ...opts,
  });
  const text = await res.text();
  try {
    return { ok: res.ok, status: res.status, data: JSON.parse(text) };
  } catch {
    return { ok: res.ok, status: res.status, data: text };
  }
}

function baseName(p) {
  if (!p) return 'workspace';
  const parts = p.replace(/\\/g, '/').split('/').filter(Boolean);
  return parts[parts.length - 1] || p;
}

async function refreshAuth() {
  const { data } = await api('/local-api/auth/state');
  state.authenticated = !!data.authenticated;
  state.hasKyronixKey = !!data.hasKyronixKey;
  state.user = data.user || null;
  state.localStreamUrl = data.localStreamUrl || '';

  const dot = el('auth-dot');
  const userLabel = el('sidebar-user-label');
  const banner = el('auth-banner');
  const ghBtn = el('btn-github-login');
  const keyBtn = el('btn-setup-key');

  if (state.authenticated && state.user) {
    dot.className = 'status-dot online';
    userLabel.textContent = state.user.name || state.user.login || 'Settings';
    el('modal-github-status').textContent = `Signed in as @${state.user.login}`;
    el('btn-modal-github').classList.add('hidden');
    el('btn-modal-logout').classList.remove('hidden');

    if (!state.hasKyronixKey) {
      banner.classList.remove('hidden');
      el('auth-banner-title').textContent = 'Add your Kyronix API Key';
      el('auth-banner-desc').textContent = 'Paste your kyr_... key from the Kyronix dashboard to run Groq GPT-OSS agents.';
      ghBtn.classList.add('hidden');
      keyBtn.classList.remove('hidden');
    } else {
      banner.classList.add('hidden');
    }
  } else {
    dot.className = 'status-dot offline';
    userLabel.textContent = 'Settings';
    el('modal-github-status').textContent = 'Not signed in';
    el('btn-modal-github').classList.remove('hidden');
    el('btn-modal-logout').classList.add('hidden');
    banner.classList.remove('hidden');
    ghBtn.classList.remove('hidden');
    keyBtn.classList.add('hidden');
  }
}

async function refreshWorkspaces() {
  const { data } = await api('/local-api/workspaces');
  state.activeWorkspace = data.activeWorkspace || '';
  state.workspaces = data.workspaces || [];
  state.conversations = data.conversations || [];

  el('active-workspace-name').textContent = baseName(state.activeWorkspace);
  el('term-cwd-label').textContent = baseName(state.activeWorkspace);

  const wsList = el('workspaces-list');
  wsList.innerHTML = '';
  state.workspaces.forEach((ws) => {
    const btn = document.createElement('button');
    btn.className = `tree-item ${ws === state.activeWorkspace ? 'active' : ''}`;
    btn.innerHTML = `<span class="tree-item-label">${baseName(ws)}</span>`;
    btn.onclick = async () => {
      await api('/local-api/workspaces', { method: 'POST', body: JSON.stringify({ path: ws }) });
      await refreshWorkspaces();
    };
    wsList.appendChild(btn);
  });

  const convList = el('conversations-list');
  convList.innerHTML = '';
  state.conversations.forEach((c) => {
    const row = document.createElement('div');
    row.className = `tree-item conv-row ${c.id === state.activeSessionId ? 'active' : ''}`;
    row.onclick = () => openExistingChat(c);

    const label = document.createElement('span');
    label.className = 'tree-item-label';
    label.textContent = c.title;

    const meta = document.createElement('span');
    meta.className = 'tree-item-meta';
    meta.textContent = c.updatedAt || '';

    const actions = document.createElement('span');
    actions.className = 'conv-actions';

    const renameBtn = document.createElement('button');
    renameBtn.type = 'button';
    renameBtn.className = 'conv-action-btn';
    renameBtn.title = 'Rename chat';
    renameBtn.textContent = '✎';
    renameBtn.onclick = async (e) => {
      e.stopPropagation();
      const next = window.prompt('Rename conversation:', c.title);
      if (!next || !next.trim() || next.trim() === c.title) return;
      await api('/local-api/chat/rename', {
        method: 'POST',
        body: JSON.stringify({ sessionId: c.id, title: next.trim() }),
      });
      if (c.id === state.activeSessionId) {
        el('active-chat-title').textContent = next.trim();
      }
      await refreshWorkspaces();
    };

    const delBtn = document.createElement('button');
    delBtn.type = 'button';
    delBtn.className = 'conv-action-btn danger';
    delBtn.title = 'Delete chat';
    delBtn.textContent = '×';
    delBtn.onclick = async (e) => {
      e.stopPropagation();
      await api('/local-api/chat/delete', {
        method: 'POST',
        body: JSON.stringify({ sessionId: c.id }),
      });
      if (c.id === state.activeSessionId) {
        state.activeSessionId = null;
        el('active-chat-title').textContent = 'New Conversation';
        el('messages').innerHTML = '';
      }
      await refreshWorkspaces();
    };

    actions.appendChild(renameBtn);
    actions.appendChild(delBtn);
    row.appendChild(label);
    row.appendChild(meta);
    row.appendChild(actions);
    convList.appendChild(row);
  });
}

async function createNewChat() {
  if (!state.authenticated || !state.hasKyronixKey) {
    openSettingsModal();
    return;
  }
  const agent = el('agent-select').value;
  const { ok, data } = await api('/local-api/chat/init', {
    method: 'POST',
    body: JSON.stringify({ agent }),
  });
  if (!ok) {
    appendAssistantMessage(`Error initializing chat: ${data.error || 'Unknown error'}`);
    return;
  }
  state.activeSessionId = data.sessionId;
  el('active-chat-title').textContent = 'New Conversation';
  el('messages').innerHTML = '';
  await refreshWorkspaces();
}

function parseHistoricalTools(rawText) {
  if (!rawText) return [];
  const tools = [];
  const toolRe = /<tool\s+name=["']([^"']+)["'][^>]*>([\s\S]*?)<\/tool>/gi;
  let m;
  while ((m = toolRe.exec(rawText)) !== null) {
    const tool = m[1];
    const body = m[2];
    const args = {};
    const argRe = /<([a-zA-Z0-9_]+)>([\s\S]*?)<\/\1>/g;
    let am;
    while ((am = argRe.exec(body)) !== null) {
      args[am[1]] = am[2].trim();
    }
    tools.push({ tool, args, success: true });
  }
  return tools;
}

async function openExistingChat(conv) {
  state.activeSessionId = conv.id;
  el('active-chat-title').textContent = conv.title;
  el('messages').innerHTML = '';
  const { body } = createAssistantBlock();
  body.textContent = 'Loading chat history...';

  await api('/local-api/chat/load', {
    method: 'POST',
    body: JSON.stringify({ sessionId: conv.id }),
  });

  const histRes = await api(`/local-api/chat/history?sessionId=${encodeURIComponent(conv.id)}`);
  el('messages').innerHTML = '';

  if (histRes.ok && histRes.data && Array.isArray(histRes.data.chat)) {
    for (const msg of histRes.data.chat) {
      if (msg.role === 'user') {
        if (msg.content && msg.content.startsWith('Local tool execution results:\n')) {
          continue;
        }
        appendUserMessage(msg.content || '');
      } else if (msg.role === 'assistant') {
        const raw = msg.content || '';
        const plans = extractPlans(raw);
        const visible = extractVisibleMessage(raw, false);
        const tools = parseHistoricalTools(raw);
        if (plans.length > 0 || visible || tools.length > 0) {
          const { body: aBody, toolsContainer, planContainer } = createAssistantBlock();
          renderPlanCards(planContainer, plans);
          if (visible) {
            renderMarkdownToElement(aBody, visible);
          }
          tools.forEach((t) => {
            if (['write_file', 'modify_line_between', 'write_in_between', 'delete_line', 'delete_file'].includes(t.tool)) {
              const card = document.createElement('div');
              card.className = 'tool-card';
              const left = document.createElement('span');
              left.textContent = `${t.tool}: ${(t.args && t.args.path) || 'file'}`;
              const right = document.createElement('span');
              right.textContent = 'Saved';
              card.appendChild(left);
              card.appendChild(right);
              toolsContainer.appendChild(card);
            } else {
              renderNonEditToolPill(toolsContainer, t);
            }
          });
        }
      }
    }
  } else if (!histRes.ok) {
    appendAssistantMessage(`Failed to load chat history: ${(histRes.data && histRes.data.error) || 'Unknown error'}`);
  }

  await refreshWorkspaces();
}

function appendUserMessage(text) {
  const empty = el('empty-state');
  if (empty) empty.remove();

  const row = document.createElement('div');
  row.className = 'msg-user-row';
  const bubble = document.createElement('div');
  bubble.className = 'msg-user-bubble';
  bubble.textContent = text;
  row.appendChild(bubble);
  el('messages').appendChild(row);
  el('messages').scrollTop = el('messages').scrollHeight;
}

function createAssistantBlock() {
  const empty = el('empty-state');
  if (empty) empty.remove();

  const wrap = document.createElement('div');
  wrap.className = 'msg-assistant';

  const planContainer = document.createElement('div');
  wrap.appendChild(planContainer);

  const body = document.createElement('div');
  body.className = 'msg-assistant-body';
  wrap.appendChild(body);

  const toolsContainer = document.createElement('div');
  wrap.appendChild(toolsContainer);

  const actions = document.createElement('div');
  actions.className = 'msg-actions';
  actions.innerHTML = '<span>just now</span>';
  wrap.appendChild(actions);

  el('messages').appendChild(wrap);
  return { body, toolsContainer, planContainer };
}

function appendAssistantMessage(text) {
  const { body } = createAssistantBlock();
  renderMarkdownToElement(body, text);
}

function formatInlineMarkdown(escapedLine) {
  return escapedLine
    .replace(/`([^`]+)`/g, '<code>$1</code>')
    .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
    .replace(/\*([^*]+)\*/g, '<em>$1</em>')
    .replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, '<a href="$2" target="_blank" rel="noopener noreferrer">$1</a>');
}

function renderMarkdownToElement(container, rawText) {
  const text = String(rawText || '');
  if (!text) {
    container.innerHTML = '';
    return;
  }

  container.innerHTML = '';
  const fenceRe = /```([a-zA-Z0-9_+-]*)\n([\s\S]*?)(?:```|$)/g;
  let lastIdx = 0;
  let match;

  const appendTextSegment = (segment) => {
    const lines = segment.replace(/\r\n/g, '\n').split('\n');
    let listEl = null;
    let listTag = '';
    const flushList = () => {
      if (listEl) {
        container.appendChild(listEl);
        listEl = null;
        listTag = '';
      }
    };

    lines.forEach((line) => {
      const trimmed = line.trim();
      if (!trimmed) {
        flushList();
        return;
      }

      const hMatch = trimmed.match(/^(#{1,3})\s+(.*)$/);
      if (hMatch) {
        flushList();
        const tag = `h${hMatch[1].length + 1}`;
        const h = document.createElement(tag);
        h.className = 'md-heading';
        h.innerHTML = formatInlineMarkdown(escapeHtml(hMatch[2]));
        container.appendChild(h);
        return;
      }

      const ulMatch = trimmed.match(/^[-*]\s+(.*)$/);
      if (ulMatch) {
        if (listTag !== 'ul') {
          flushList();
          listEl = document.createElement('ul');
          listEl.className = 'md-list';
          listTag = 'ul';
        }
        const li = document.createElement('li');
        li.innerHTML = formatInlineMarkdown(escapeHtml(ulMatch[1]));
        listEl.appendChild(li);
        return;
      }

      const olMatch = trimmed.match(/^\d+\.\s+(.*)$/);
      if (olMatch) {
        if (listTag !== 'ol') {
          flushList();
          listEl = document.createElement('ol');
          listEl.className = 'md-list';
          listTag = 'ol';
        }
        const li = document.createElement('li');
        li.innerHTML = formatInlineMarkdown(escapeHtml(olMatch[1]));
        listEl.appendChild(li);
        return;
      }

      flushList();
      const p = document.createElement('p');
      p.className = 'md-p';
      p.innerHTML = formatInlineMarkdown(escapeHtml(line));
      container.appendChild(p);
    });
    flushList();
  };

  while ((match = fenceRe.exec(text)) !== null) {
    if (match.index > lastIdx) {
      appendTextSegment(text.slice(lastIdx, match.index));
    }
    const lang = match[1] || 'code';
    const codeText = match[2].replace(/\n$/, '');

    const block = document.createElement('div');
    block.className = 'md-code-block';

    const header = document.createElement('div');
    header.className = 'md-code-header';
    const langSpan = document.createElement('span');
    langSpan.textContent = lang;
    const copyBtn = document.createElement('button');
    copyBtn.type = 'button';
    copyBtn.className = 'md-copy-btn';
    copyBtn.textContent = 'Copy';
    copyBtn.onclick = async () => {
      try {
        await navigator.clipboard.writeText(codeText);
        copyBtn.textContent = 'Copied!';
        setTimeout(() => { copyBtn.textContent = 'Copy'; }, 1500);
      } catch {}
    };
    header.appendChild(langSpan);
    header.appendChild(copyBtn);

    const pre = document.createElement('pre');
    pre.className = 'md-code-pre';
    const code = document.createElement('code');
    code.textContent = codeText;
    pre.appendChild(code);

    block.appendChild(header);
    block.appendChild(pre);
    container.appendChild(block);

    lastIdx = fenceRe.lastIndex;
  }

  if (lastIdx < text.length) {
    appendTextSegment(text.slice(lastIdx));
  }
}

function extractPlans(rawText) {
  if (!rawText) return [];
  const plans = [];
  const planRe = /<plan>([\s\S]*?)<\/plan>/gi;
  let m;
  while ((m = planRe.exec(rawText)) !== null) {
    const text = m[1].trim();
    if (text) plans.push(text);
  }
  return plans;
}

function parsePlanSteps(plans) {
  const steps = [];
  for (const planText of plans) {
    const lines = String(planText)
      .split(/\r?\n/)
      .map((l) => l.replace(/^\s*(?:[-*•]|\d+[.)])\s+/, '').trim())
      .filter(Boolean);
    if (lines.length > 0) {
      steps.push(...lines);
    }
  }
  return steps;
}

function renderPlanCards(planContainer, plans, isStreaming = false) {
  if (!planContainer || !Array.isArray(plans) || plans.length === 0) return;
  const steps = parsePlanSteps(plans);
  if (steps.length === 0) return;

  const doneCount = isStreaming ? Math.max(0, steps.length - 1) : steps.length;
  const totalCount = steps.length;
  const pct = totalCount > 0 ? Math.round((doneCount / totalCount) * 100) : 100;
  const radius = 7;
  const circ = 2 * Math.PI * radius;
  const dashOffset = circ - (pct / 100) * circ;

  let card = planContainer.querySelector('.plan-card');
  const isCollapsed = card ? card.classList.contains('is-collapsed') : false;

  if (!card) {
    card = document.createElement('div');
    card.className = 'plan-card';
    planContainer.appendChild(card);
  }

  const rowsHtml = steps
    .map((label, idx) => {
      const stateClass =
        idx < doneCount ? 'is-done' : idx === doneCount && isStreaming ? 'is-active' : 'is-pending';
      const iconSvg =
        stateClass === 'is-done'
          ? `<svg width="16" height="16" viewBox="0 0 16 16" fill="none"><circle cx="8" cy="8" r="7.5" fill="#9ca3af"/><path d="M5 8.2l2 2 4-4.2" stroke="#ffffff" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>`
          : stateClass === 'is-active'
            ? `<svg width="16" height="16" viewBox="0 0 16 16" fill="none"><circle cx="8" cy="8" r="7" stroke="#111827" stroke-width="1.5"/><path d="M5.5 8h5m0 0L8.5 6m2 2L8.5 10" stroke="#111827" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg>`
            : `<svg width="16" height="16" viewBox="0 0 16 16" fill="none"><circle cx="8" cy="8" r="7" stroke="#d1d5db" stroke-width="1.5"/></svg>`;
      const pillHtml =
        stateClass === 'is-active' ? `<span class="plan-task-pill">Running</span>` : '';
      return `<div class="plan-task-row ${stateClass}">
        <div class="plan-task-left">
          <span class="plan-task-icon">${iconSvg}</span>
          <span class="plan-task-label">${escapeHtml(label)}</span>
        </div>
        ${pillHtml}
      </div>`;
    })
    .join('');

  card.innerHTML = `
    <button type="button" class="plan-card-header">
      <span class="plan-header-left">
        <svg width="18" height="18" viewBox="0 0 18 18" fill="none" aria-hidden="true">
          <circle cx="9" cy="9" r="${radius}" stroke="#e5e7eb" stroke-width="2.2" />
          <circle cx="9" cy="9" r="${radius}" stroke="#111827" stroke-width="2.2"
            stroke-dasharray="${circ.toFixed(2)}" stroke-dashoffset="${dashOffset.toFixed(2)}"
            stroke-linecap="round" transform="rotate(-90 9 9)" />
        </svg>
        <span>Tasks</span>
      </span>
      <span class="plan-header-right">
        <span>${doneCount}/${totalCount}</span>
        <span class="plan-chev">
          <svg width="14" height="14" viewBox="0 0 16 16" fill="none">
            <path d="M4 10l4-4 4 4" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>
          </svg>
        </span>
      </span>
    </button>
    <div class="plan-card-body${isCollapsed ? ' hidden' : ''}">${rowsHtml}</div>
  `;

  const header = card.querySelector('.plan-card-header');
  const content = card.querySelector('.plan-card-body');
  if (header && content) {
    header.onclick = () => {
      const collapsed = content.classList.toggle('hidden');
      card.classList.toggle('is-collapsed', collapsed);
    };
  }
}

function extractVisibleMessage(rawText, isStreaming) {
  if (!rawText) return '';

  // 1. If there is a <summary>...</summary> block, prefer its clean content + any outside prose
  const summaries = [];
  const summaryRe = /<summary>([\s\S]*?)<\/summary>/gi;
  let m;
  while ((m = summaryRe.exec(rawText)) !== null) {
    const s = m[1].trim();
    if (s) summaries.push(s);
  }

  // Strip all KML tags/blocks to see if there is normal conversational prose outside <kyronix>
  let plain = rawText
    .replace(/<kyronix>/gi, '')
    .replace(/<\/kyronix>/gi, '')
    .replace(/<plan>[\s\S]*?<\/plan>/gi, '')
    .replace(/<status>[\s\S]*?<\/status>/gi, '')
    .replace(/<summary>[\s\S]*?<\/summary>/gi, '')
    .replace(/<tool\b[\s\S]*?<\/tool>/gi, '')
    // Hide unclosed partial tags while streaming
    .replace(/<(plan|tool|status|summary|kyronix)[\s\S]*$/gi, '')
    .trim();

  const parts = [];
  if (plain) parts.push(plain);
  if (summaries.length > 0) parts.push(summaries.join('\n\n'));

  if (parts.length > 0) {
    return parts.join('\n\n');
  }

  if (isStreaming) {
    // Show current <plan> or status while tools are being emitted
    const planMatch = rawText.match(/<plan>([\s\S]*?)(?:<\/plan>|$)/i);
    if (planMatch && planMatch[1].trim()) {
      return planMatch[1].trim();
    }
    return 'Working...';
  }
  return '';
}

function escapeHtml(str) {
  return String(str ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

function buildDiffPanel(fileStat) {
  const panel = document.createElement('div');
  panel.className = 'file-diff-panel hidden';

  const lines = Array.isArray(fileStat.diff) ? fileStat.diff : [];
  if (lines.length === 0) {
    const empty = document.createElement('div');
    empty.className = 'diff-empty';
    empty.textContent = 'No line changes';
    panel.appendChild(empty);
    return panel;
  }

  lines.forEach((d) => {
    const lineEl = document.createElement('div');
    const kind = d.type === 'add' ? 'add' : d.type === 'del' ? 'del' : 'ctx';
    lineEl.className = `diff-line diff-line-${kind}`;

    const oldNum = document.createElement('span');
    oldNum.className = 'diff-ln';
    oldNum.textContent = d.oldLine ? String(d.oldLine) : '';

    const newNum = document.createElement('span');
    newNum.className = 'diff-ln';
    newNum.textContent = d.newLine ? String(d.newLine) : '';

    const sign = document.createElement('span');
    sign.className = 'diff-sign';
    sign.textContent = d.type === 'add' ? '+' : d.type === 'del' ? '-' : ' ';

    const code = document.createElement('span');
    code.className = 'diff-text';
    code.textContent = d.text || '';

    lineEl.appendChild(oldNum);
    lineEl.appendChild(newNum);
    lineEl.appendChild(sign);
    lineEl.appendChild(code);
    panel.appendChild(lineEl);
  });

  return panel;
}

function renderFilesEditedCard(container, filesEdited) {
  if (!Array.isArray(filesEdited) || filesEdited.length === 0) return;
  let card = container.querySelector('.files-edited-card');
  if (!card) {
    card = document.createElement('div');
    card.className = 'files-edited-card';
    container.appendChild(card);
  }
  filesEdited.forEach((f) => {
    const row = document.createElement('div');
    row.className = 'file-edit-row clickable';
    row.setAttribute('role', 'button');
    row.tabIndex = 0;

    const dirLabel = f.dirPath ? (f.dirPath.startsWith('/') ? f.dirPath : '/' + f.dirPath) : '';
    row.innerHTML = `
      <div class="file-edit-left">
        <span class="file-diff-chevron">▸</span>
        <span class="file-ext-badge">${escapeHtml(f.ext || 'file')}</span>
        <span class="file-edit-name">${escapeHtml(f.fileName)}</span>
        <span class="file-edit-dir">${escapeHtml(dirLabel)}</span>
      </div>
      <div class="file-edit-diff">
        <span class="diff-add">+${f.added}</span>
        <span class="diff-del">-${f.removed}</span>
      </div>
    `;

    const diffPanel = buildDiffPanel(f);
    const toggle = () => {
      const open = !diffPanel.classList.contains('hidden');
      diffPanel.classList.toggle('hidden', open);
      const chev = row.querySelector('.file-diff-chevron');
      if (chev) chev.textContent = open ? '▸' : '▾';
    };
    row.onclick = toggle;
    row.onkeydown = (e) => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        toggle();
      }
    };

    card.appendChild(row);
    card.appendChild(diffPanel);
  });
}

function renderPermissionCard(container, req) {
  const card = document.createElement('div');
  card.className = 'permission-card';

  const title = document.createElement('div');
  title.className = 'permission-title';
  title.textContent = req.question || 'Allow running command?';
  card.appendChild(title);

  if (req.command) {
    const cmdBox = document.createElement('div');
    cmdBox.className = 'permission-cmd';
    cmdBox.textContent = req.command;
    card.appendChild(cmdBox);
  }

  const actions = document.createElement('div');
  actions.className = 'permission-actions';

  const statusEl = document.createElement('div');
  statusEl.className = 'permission-status hidden';

  (req.options || []).forEach((opt) => {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'perm-btn';
    if (opt.value === 'allow_once' || opt.value === 'allow_session') {
      btn.classList.add('primary');
    } else if (opt.value === 'deny') {
      btn.classList.add('danger');
    }
    btn.textContent = opt.label;
    btn.onclick = async () => {
      actions.querySelectorAll('button').forEach((b) => { b.disabled = true; });
      const permUrl = (state.localStreamUrl || '') + '/local-api/permission/respond';
      await api(permUrl, {
        method: 'POST',
        body: JSON.stringify({ requestId: req.requestId, decision: opt.value }),
      });
      actions.classList.add('hidden');
      statusEl.textContent = opt.value === 'deny' ? 'User declined the permission' : `Approved: ${opt.label}`;
      statusEl.classList.remove('hidden');
    };
    actions.appendChild(btn);
  });

  card.appendChild(actions);
  card.appendChild(statusEl);
  container.appendChild(card);
  el('messages').scrollTop = el('messages').scrollHeight;
}

function renderCommandOutputEvent(container, evt) {
  const cmd = evt.command || 'command';
  let card = Array.from(container.querySelectorAll('.cmd-live-card'))
    .reverse()
    .find((c) => c.dataset.cmd === cmd && c.dataset.finalized !== 'true');

  if (!card) {
    card = document.createElement('div');
    card.className = 'tool-card tool-card-cmd cmd-live-card';
    card.dataset.cmd = cmd;
    card.innerHTML = `
      <div class="tool-card-header">
        <span class="tool-card-title"></span>
        <span class="tool-card-status running">Running...</span>
      </div>
      <pre class="cmd-output-pre hidden"></pre>
    `;
    card.querySelector('.tool-card-title').textContent = `Running command: ${cmd}`;
    container.appendChild(card);
  }

  const pre = card.querySelector('.cmd-output-pre');
  if (evt.chunk) {
    pre.classList.remove('hidden');
    pre.textContent += evt.chunk;
    pre.scrollTop = pre.scrollHeight;
  }
  if (evt.done) {
    const statusEl = card.querySelector('.tool-card-status');
    if (statusEl && statusEl.textContent === 'Running...') {
      statusEl.textContent = 'Finished';
      statusEl.classList.remove('running');
    }
  }
  el('messages').scrollTop = el('messages').scrollHeight;
}

function renderNonEditToolPill(container, t) {
  const isEditTool = ['write_file', 'modify_line_between', 'write_in_between', 'delete_line', 'delete_file'].includes(t.tool);
  if (isEditTool && t.success) {
    return;
  }

  if (t.tool === 'terminal' && t.args && t.args.command) {
    const cmd = t.args.command;
    let card = Array.from(container.querySelectorAll('.cmd-live-card'))
      .reverse()
      .find((c) => c.dataset.cmd === cmd && c.dataset.finalized !== 'true');

    if (!card) {
      card = document.createElement('div');
      card.className = 'tool-card tool-card-cmd';
      card.innerHTML = `
        <div class="tool-card-header">
          <span class="tool-card-title"></span>
          <span class="tool-card-status"></span>
        </div>
        <pre class="cmd-output-pre hidden"></pre>
      `;
      container.appendChild(card);
    }

    card.dataset.finalized = 'true';
    card.querySelector('.tool-card-title').textContent = `Ran command: ${cmd}`;
    const statusEl = card.querySelector('.tool-card-status');
    statusEl.textContent = t.success ? 'OK' : 'Error';
    statusEl.className = `tool-card-status ${t.success ? 'ok' : 'err'}`;

    const outText = [t.output, !t.success && t.error ? t.error : ''].filter(Boolean).join('\n');
    const pre = card.querySelector('.cmd-output-pre');
    if (outText) {
      pre.textContent = outText;
      pre.classList.remove('hidden');
    }
    return;
  }

  if (t.tool === 'browser_screenshot' || t.tool === 'screenshot') {
    let imgPath = (t.args && t.args.path) || '';
    if (!imgPath && t.output) {
      const m = t.output.match(/Saved screenshot to\s+([^\s(]+)/i);
      if (m) imgPath = m[1];
    }
    if (t.success && imgPath) {
      const card = document.createElement('div');
      card.className = 'tool-card tool-card-cmd';
      const header = document.createElement('div');
      header.className = 'tool-card-header';
      header.innerHTML = `<span class="tool-card-title"></span><span class="tool-card-status ok">OK</span>`;
      header.querySelector('.tool-card-title').textContent = `Screenshot: ${imgPath}`;

      const img = document.createElement('img');
      img.className = 'browser-screenshot-img';
      img.alt = 'Browser screenshot';
      img.src = `/local-api/files/raw?path=${encodeURIComponent(imgPath)}&t=${Date.now()}`;

      card.appendChild(header);
      card.appendChild(img);
      container.appendChild(card);
      return;
    }
  }

  const card = document.createElement('div');
  card.className = 'tool-card';
  let label = t.tool;
  if (t.tool === 'read_file' && t.args && t.args.path) {
    label = `Read ${baseName(t.args.path)}`;
  } else if (t.tool === 'list_dir' && t.args && t.args.path) {
    label = `Listed ${t.args.path}`;
  } else if ((t.tool === 'open_browser' || t.tool === 'navigate') && t.args && (t.args.url || t.args.link)) {
    label = `Opened browser: ${t.args.url || t.args.link}`;
  } else if ((t.tool === 'browser_click' || t.tool === 'click') && t.args && t.args.selector) {
    label = `Clicked: ${t.args.selector}`;
  } else if ((t.tool === 'browser_type' || t.tool === 'type') && t.args && t.args.selector) {
    label = `Typed into: ${t.args.selector}`;
  } else if (t.tool === 'browser_screenshot' || t.tool === 'screenshot') {
    label = `Captured browser screenshot`;
  } else if (t.tool === 'browser_read' || t.tool === 'read_page') {
    label = `Read browser page`;
  } else if (!t.success && t.error) {
    label = `${t.tool}: ${t.error}`;
  }
  const left = document.createElement('span');
  left.textContent = label;
  const right = document.createElement('span');
  right.textContent = t.success ? 'OK' : 'Error';
  card.appendChild(left);
  card.appendChild(right);
  container.appendChild(card);
}

function setSendButtonStreaming(isStreaming) {
  const btn = el('btn-send');
  if (!btn) return;
  if (isStreaming) {
    btn.classList.add('stopping');
    btn.title = 'Stop generation';
    btn.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor"><rect x="6" y="6" width="12" height="12" rx="2"/></svg>';
  } else {
    btn.classList.remove('stopping');
    btn.title = 'Send message';
    btn.innerHTML = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><line x1="12" y1="19" x2="12" y2="5"/><polyline points="5 12 12 5 19 12"/></svg>';
  }
}

async function sendMessage() {
  if (state.streaming) {
    if (state.abortController) {
      state.abortController.abort();
    }
    return;
  }

  const payload = state.composer
    ? state.composer.getPromptAndMentions()
    : { text: '', mentions: [] };
  const prompt = payload.text;
  const mentions = payload.mentions || [];
  if (!prompt) return;

  if (!state.authenticated || !state.hasKyronixKey) {
    openSettingsModal();
    return;
  }

  if (!state.activeSessionId) {
    await createNewChat();
    if (!state.activeSessionId) return;
  }

  if (state.composer) state.composer.clear();
  appendUserMessage(prompt);

  state.streaming = true;
  state.abortController = new AbortController();
  setSendButtonStreaming(true);

  const { body, toolsContainer, planContainer } = createAssistantBlock();
  body.textContent = 'Thinking...';
  let turnRaw = '';
  const completedTurnsText = [];

  const updateVisibleBody = (streamingNow) => {
    renderPlanCards(planContainer, extractPlans(turnRaw), streamingNow);
    const currentVisible = extractVisibleMessage(turnRaw, streamingNow);
    const combined = [...completedTurnsText, currentVisible].filter(Boolean).join('\n\n');
    if (combined) {
      renderMarkdownToElement(body, combined);
    } else {
      body.textContent = streamingNow ? 'Thinking...' : '';
    }
    el('messages').scrollTop = el('messages').scrollHeight;
  };

  try {
    const streamUrl = (state.localStreamUrl || '') + '/local-api/chat/send';
    const res = await fetch(streamUrl, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      signal: state.abortController.signal,
      body: JSON.stringify({
        sessionId: state.activeSessionId,
        input: prompt,
        mentions,
        agent: el('agent-select').value,
        provider: state.selectedProvider,
        model: state.selectedModel,
      }),
    });

    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';

    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      const lines = buffer.split('\n');
      buffer = lines.pop() || '';

      for (const line of lines) {
        const trimmed = line.trim();
        if (!trimmed.startsWith('data:')) continue;
        const raw = trimmed.slice(5).trim();
        if (!raw) continue;
        try {
          const evt = JSON.parse(raw);
          if (evt.type === 'token' && evt.token) {
            turnRaw += evt.token;
            updateVisibleBody(true);
          } else if (evt.type === 'permission' && evt.request) {
            renderPermissionCard(toolsContainer, evt.request);
          } else if (evt.type === 'cmd_output') {
            renderCommandOutputEvent(toolsContainer, evt);
          } else if (evt.type === 'tools') {
            const finalized = extractVisibleMessage(turnRaw, false);
            if (finalized) completedTurnsText.push(finalized);
            turnRaw = '';
            if (Array.isArray(evt.filesEdited)) {
              renderFilesEditedCard(toolsContainer, evt.filesEdited);
            }
            if (Array.isArray(evt.results)) {
              evt.results.forEach((t) => renderNonEditToolPill(toolsContainer, t));
            }
            updateVisibleBody(true);
          } else if (evt.type === 'done') {
            updateVisibleBody(false);
          } else if (evt.type === 'error') {
            completedTurnsText.push(`[Error: ${evt.error}]`);
            updateVisibleBody(false);
          }
        } catch {}
      }
    }
    updateVisibleBody(false);
  } catch (err) {
    if (err && err.name === 'AbortError') {
      const partial = extractVisibleMessage(turnRaw, false);
      if (partial) completedTurnsText.push(partial);
      completedTurnsText.push('*[Stopped by user]*');
      turnRaw = '';
      updateVisibleBody(false);
    } else {
      completedTurnsText.push(`[Error: ${(err && err.message) || err}]`);
      updateVisibleBody(false);
    }
  } finally {
    state.streaming = false;
    state.abortController = null;
    setSendButtonStreaming(false);
    await refreshWorkspaces();
  }
}

function openSettingsModal() {
  el('modal-error').classList.add('hidden');
  el('settings-modal').classList.remove('hidden');
  api('/local-api/settings/github-token').then(({ ok, data }) => {
    const inp = el('input-github-token');
    if (ok && data?.hasGithubToken && inp) {
      inp.placeholder = 'Saved (enter new token to replace)';
    }
  }).catch(() => {});
}

function closeSettingsModal() {
  el('settings-modal').classList.add('hidden');
}

function toggleSidebar() {
  const collapsed = el('sidebar').classList.toggle('collapsed');
  el('btn-reopen-sidebar').classList.toggle('hidden', !collapsed);
}

function syncThemeToggleUI() {
  const isDark = document.documentElement.getAttribute('data-theme') === 'dark';
  const moon = el('theme-icon-moon');
  const sun = el('theme-icon-sun');
  if (moon && sun) {
    moon.classList.toggle('hidden', isDark);
    sun.classList.toggle('hidden', !isDark);
  }
  const btn = el('btn-theme-toggle');
  if (btn) {
    btn.title = isDark ? 'Switch to light mode' : 'Switch to dark mode';
  }
}

function toggleTheme() {
  const isDark = document.documentElement.getAttribute('data-theme') === 'dark';
  const next = isDark ? 'light' : 'dark';
  if (next === 'dark') {
    document.documentElement.setAttribute('data-theme', 'dark');
  } else {
    document.documentElement.removeAttribute('data-theme');
  }
  try {
    localStorage.setItem('coding_studio_theme', next);
  } catch (_) {}
  syncThemeToggleUI();
}

async function init() {
  syncThemeToggleUI();
  const themeBtn = el('btn-theme-toggle');
  if (themeBtn) themeBtn.onclick = toggleTheme;
  el('btn-toggle-sidebar').onclick = toggleSidebar;
  el('btn-reopen-sidebar').onclick = toggleSidebar;
  window.addEventListener('keydown', (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'b') {
      e.preventDefault();
      toggleSidebar();
    }
  });
  el('btn-toggle-terminal').onclick = () => el('terminal-pane').classList.toggle('hidden');
  el('btn-clear-term').onclick = () => { el('terminal-output').textContent = ''; };

  el('btn-new-chat').onclick = createNewChat;
  el('btn-new-chat-mini').onclick = createNewChat;
  el('btn-open-settings').onclick = openSettingsModal;
  el('btn-open-customizations').onclick = openSettingsModal;
  el('btn-setup-key').onclick = openSettingsModal;
  el('btn-close-modal').onclick = closeSettingsModal;
  el('btn-cancel-modal').onclick = closeSettingsModal;

  const startGitHub = async () => {
    await api('/local-api/auth/github', { method: 'POST' });
    // Poll briefly while user finishes GitHub OAuth in browser
    const timer = setInterval(async () => {
      await refreshAuth();
      if (state.authenticated) {
        clearInterval(timer);
      }
    }, 2000);
    setTimeout(() => clearInterval(timer), 60000);
  };
  el('btn-github-login').onclick = startGitHub;
  el('btn-modal-github').onclick = startGitHub;

  el('btn-modal-logout').onclick = async () => {
    await api('/local-api/auth/logout', { method: 'POST' });
    await refreshAuth();
  };

  el('btn-save-settings').onclick = async () => {
    const apiKey = el('input-kyronix-key').value.trim();
    const customAgentId = el('input-custom-agent').value.trim();
    const githubTokenEl = el('input-github-token');
    const githubToken = githubTokenEl ? githubTokenEl.value.trim() : '';
    if (githubToken) {
      await api('/local-api/settings/github-token', {
        method: 'POST',
        body: JSON.stringify({ token: githubToken }),
      });
      if (githubTokenEl) githubTokenEl.value = '';
    }
    const { ok, data } = await api('/local-api/settings/kyronix-key', {
      method: 'POST',
      body: JSON.stringify({ apiKey, customAgentId }),
    });
    if (!ok) {
      el('modal-error').textContent = data.error || 'Failed to save Kyronix API key';
      el('modal-error').classList.remove('hidden');
      return;
    }
    closeSettingsModal();
    await refreshAuth();
  };

  const pickWorkspace = async () => {
    await api('/local-api/workspaces/pick', { method: 'POST' });
    await refreshWorkspaces();
  };
  el('btn-add-workspace').onclick = pickWorkspace;
  el('btn-pick-folder-top').onclick = pickWorkspace;
  el('btn-composer-folder').onclick = pickWorkspace;

  el('btn-close-session').onclick = async () => {
    if (!state.activeSessionId) return;
    await api('/local-api/chat/close', {
      method: 'POST',
      body: JSON.stringify({ sessionId: state.activeSessionId }),
    });
    state.activeSessionId = null;
    el('active-chat-title').textContent = 'Session Closed';
  };

  el('btn-send').onclick = sendMessage;
  initLexicalComposerUI();

  el('terminal-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const cmdInput = el('terminal-cmd');
    const command = cmdInput.value.trim();
    if (!command) return;
    cmdInput.value = '';

    const outEl = el('terminal-output');
    outEl.textContent += `\n> ${command}\n`;
    const { data } = await api('/local-api/terminal/run', {
      method: 'POST',
      body: JSON.stringify({ command }),
    });
    if (data.cwd) {
      el('term-cwd-label').textContent = baseName(data.cwd);
    }
    outEl.textContent += (data.output || '') + '\n';
    outEl.scrollTop = outEl.scrollHeight;
  });

  const switchRightTab = (tab) => {
    const isFiles = tab === 'files';
    el('tab-terminal').classList.toggle('active', !isFiles);
    el('tab-files').classList.toggle('active', isFiles);
    el('terminal-pane').classList.toggle('files-expanded', isFiles);
    el('terminal-view').classList.toggle('hidden', isFiles);
    el('files-view').classList.toggle('hidden', !isFiles);
    el('btn-clear-term').classList.toggle('hidden', isFiles);
    el('btn-refresh-files').classList.toggle('hidden', !isFiles);
    if (isFiles) {
      refreshFilesTree();
    }
  };

  el('tab-terminal').onclick = () => switchRightTab('terminal');
  el('tab-files').onclick = () => switchRightTab('files');
  el('btn-refresh-files').onclick = () => refreshFilesTree();
  el('btn-close-file-viewer').onclick = () => {
    el('file-viewer-breadcrumbs').textContent = 'Select a file to preview';
    el('btn-close-file-viewer').classList.add('hidden');
    el('file-viewer-code').innerHTML = '<div class="file-viewer-empty">Click any file in the Workspace tree to view its contents with line numbers and syntax highlighting.</div>';
    document.querySelectorAll('.file-tree-row.active').forEach((r) => r.classList.remove('active'));
  };

  initModelSwitcher();
  await refreshAuth();
  await refreshWorkspaces();
  await loadWorkspaceFileIndex();
}

function flattenFileNodes(nodes, out = []) {
  if (!Array.isArray(nodes)) return out;
  for (const n of nodes) {
    if (n.isDir) {
      flattenFileNodes(n.nodes, out);
    } else {
      const parts = n.path.split('/');
      const name = parts.pop();
      const dir = parts.join('/');
      out.push({ name, path: n.path, dir });
    }
  }
  return out;
}

async function loadWorkspaceFileIndex() {
  try {
    const { ok, data } = await api('/local-api/files/tree');
    if (ok && data && Array.isArray(data.nodes)) {
      state.workspaceFiles = flattenFileNodes(data.nodes, []);
    }
  } catch {}
}

function initLexicalComposerUI() {
  const editorEl = el('lexical-editor');
  const popup = el('mention-popup');
  if (!editorEl || !popup || !window.KyronixLexical) return;

  let filtered = [];
  let activeIdx = 0;

  const hidePopup = () => {
    popup.classList.add('hidden');
    filtered = [];
    activeIdx = 0;
  };

  const selectItem = (item) => {
    if (!item || !state.composer) return;
    state.composer.insertFileMention(item.name, item.path);
    hidePopup();
  };

  const renderPopup = () => {
    if (filtered.length === 0) {
      hidePopup();
      return;
    }
    popup.innerHTML = '';
    const hdr = document.createElement('div');
    hdr.className = 'mention-popup-header';
    hdr.textContent = 'Workspace files';
    popup.appendChild(hdr);

    filtered.forEach((f, idx) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = `mention-item ${idx === activeIdx ? 'active' : ''}`;
      const spec = getFileIconSpec(f.name);
      btn.innerHTML = `
        <span class="file-ico ${spec.cls}">${escapeHtml(spec.text)}</span>
        <span class="mention-name">${escapeHtml(f.name)}</span>
        <span class="mention-dir">${escapeHtml(f.dir || '.')}</span>
      `;
      btn.onmousedown = (e) => {
        e.preventDefault();
        selectItem(f);
      };
      popup.appendChild(btn);
    });
    popup.classList.remove('hidden');
  };

  const onQueryChange = async (query) => {
    if (query === null) {
      hidePopup();
      return;
    }
    if (state.workspaceFiles.length === 0) {
      await loadWorkspaceFileIndex();
    }
    const q = query.toLowerCase();
    filtered = state.workspaceFiles
      .filter((f) => f.name.toLowerCase().includes(q) || f.path.toLowerCase().includes(q))
      .slice(0, 12);
    activeIdx = 0;
    renderPopup();
  };

  const onKeyNav = (e) => {
    if (popup.classList.contains('hidden') || filtered.length === 0) return false;
    if (e.key === 'ArrowDown') {
      activeIdx = (activeIdx + 1) % filtered.length;
      renderPopup();
      return true;
    }
    if (e.key === 'ArrowUp') {
      activeIdx = (activeIdx - 1 + filtered.length) % filtered.length;
      renderPopup();
      return true;
    }
    if (e.key === 'Enter' || e.key === 'Tab') {
      selectItem(filtered[activeIdx]);
      return true;
    }
    if (e.key === 'Escape') {
      hidePopup();
      return true;
    }
    return false;
  };

  editorEl.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Tab' || e.key === 'Escape') {
      if (onKeyNav(e)) {
        e.preventDefault();
        e.stopPropagation();
      }
    }
  });

  state.composer = window.KyronixLexical.createLexicalComposer({
    element: editorEl,
    onQueryChange,
    onSubmit: sendMessage,
    onKeyNav,
  });

  // Update empty state attribute for CSS placeholder
  state.composer.editor.registerUpdateListener(({ editorState }) => {
    editorState.read(() => {
      const isEmpty = editorEl.textContent.trim() === '';
      editorEl.classList.toggle('is-empty', isEmpty);
    });
  });
  editorEl.classList.add('is-empty');
}

function initModelSwitcher() {
  const trigger = el('btn-provider-picker');
  const dropdown = el('provider-dropdown');
  const providerList = el('provider-list');
  const modelDropdown = el('model-dropdown');
  const modelTitle = el('model-dropdown-title');
  const modelList = el('model-list');
  if (!trigger || !dropdown || !providerList || !modelDropdown || !modelList) return;

  const updateTriggerUI = () => {
    const prov = MODEL_PROVIDERS.find((p) => p.id === state.selectedProvider) || MODEL_PROVIDERS[0];
    el('active-provider-logo').innerHTML = prov.logo;
    el('active-provider-name').textContent = prov.name;
    el('active-model-name').textContent = state.selectedModel;
  };

  const renderModelsForProvider = (prov) => {
    modelTitle.innerHTML = `<span class="provider-logo">${prov.logo}</span><span>${escapeHtml(prov.name)} Models</span>`;
    modelList.innerHTML = '';
    prov.models.forEach((m) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      const isSelected = state.selectedProvider === prov.id && state.selectedModel === m.id;
      btn.className = `switcher-item ${isSelected ? 'active' : ''}`;
      btn.textContent = m.label;
      btn.onclick = (e) => {
        e.stopPropagation();
        state.selectedProvider = prov.id;
        state.selectedModel = m.id;
        updateTriggerUI();
        dropdown.classList.add('hidden');
        modelDropdown.classList.add('hidden');
      };
      modelList.appendChild(btn);
    });
    modelDropdown.classList.remove('hidden');
  };

  const renderProviders = () => {
    providerList.innerHTML = '';
    MODEL_PROVIDERS.forEach((prov) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = `switcher-item provider-item ${state.selectedProvider === prov.id ? 'active' : ''}`;
      btn.innerHTML = `
        <span class="provider-item-left">
          <span class="provider-logo">${prov.logo}</span>
          <span>${escapeHtml(prov.name)}</span>
        </span>
        <span class="provider-arrow">›</span>
      `;
      btn.onclick = (e) => {
        e.stopPropagation();
        providerList.querySelectorAll('.provider-item').forEach((b) => b.classList.remove('active'));
        btn.classList.add('active');
        renderModelsForProvider(prov);
      };
      providerList.appendChild(btn);
    });
  };

  trigger.onclick = (e) => {
    e.stopPropagation();
    const opening = dropdown.classList.contains('hidden');
    if (opening) {
      renderProviders();
      modelDropdown.classList.add('hidden');
      dropdown.classList.remove('hidden');
    } else {
      dropdown.classList.add('hidden');
      modelDropdown.classList.add('hidden');
    }
  };

  document.addEventListener('click', (e) => {
    if (!el('model-switcher').contains(e.target)) {
      dropdown.classList.add('hidden');
      modelDropdown.classList.add('hidden');
    }
  });

  updateTriggerUI();
}

function getFileIconSpec(name) {
  const ext = (name.split('.').pop() || '').toLowerCase();
  if (ext === 'js' || ext === 'jsx' || ext === 'mjs') return { text: 'JS', cls: 'badge-js' };
  if (ext === 'ts' || ext === 'tsx') return { text: 'TS', cls: 'badge-ts' };
  if (ext === 'html' || ext === 'htm') return { text: '</>', cls: 'badge-html' };
  if (ext === 'css' || ext === 'scss') return { text: '{}', cls: 'badge-css' };
  if (ext === 'go') return { text: 'GO', cls: 'badge-go' };
  if (ext === 'json') return { text: '{ }', cls: 'badge-json' };
  if (ext === 'md') return { text: 'MD', cls: 'badge-md' };
  return { text: '•', cls: 'badge-default' };
}

function highlightCodeLine(line, ext) {
  let html = escapeHtml(line);
  if (ext === 'html' || ext === 'htm' || ext === 'xml') {
    html = html
      .replace(/(&lt;!--[\s\S]*?--&gt;)/g, '<span class="tok-comment">$1</span>')
      .replace(/(&lt;\/?)([a-zA-Z0-9_-]+)/g, '$1<span class="tok-tag">$2</span>')
      .replace(/\s([a-zA-Z0-9_-]+)=/g, ' <span class="tok-attr">$1</span>=')
      .replace(/(&quot;[^&]*?&quot;|"[^"]*?")/g, '<span class="tok-str">$1</span>');
    return html;
  }
  // Comments & strings first (lightweight tokenizer)
  html = html
    .replace(/(\/\/.*)$/g, '<span class="tok-comment">$1</span>')
    .replace(/("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|`(?:[^`\\]|\\.)*`)/g, '<span class="tok-str">$1</span>')
    .replace(/\b(const|let|var|function|return|if|else|for|while|import|export|from|async|await|try|catch|finally|package|func|type|struct|interface|defer|go|select|case|default|switch|break|continue|true|false|null|nil)\b/g, '<span class="tok-kw">$1</span>')
    .replace(/\b(\d+(?:\.\d+)?)\b/g, '<span class="tok-num">$1</span>');
  return html;
}

async function refreshFilesTree() {
  const treeEl = el('files-tree');
  if (!treeEl) return;
  const { ok, data } = await api('/local-api/files/tree');
  treeEl.innerHTML = '';
  if (!ok || !data || !Array.isArray(data.nodes) || data.nodes.length === 0) {
    treeEl.innerHTML = '<div class="files-empty">No files in workspace</div>';
    return;
  }

  const rootLabel = document.createElement('div');
  rootLabel.className = 'file-tree-root';
  rootLabel.innerHTML = `<span class="folder-ico">📁</span><span>${escapeHtml(baseName(data.root || state.activeWorkspace))}</span>`;
  treeEl.appendChild(rootLabel);

  const appendNodes = (target, list, depth) => {
    list.forEach((n) => {
      const row = document.createElement('button');
      row.type = 'button';
      row.className = 'file-tree-row';
      row.style.paddingLeft = `${10 + depth * 14}px`;

      if (n.isDir) {
        row.innerHTML = `<span class="tree-chev">▸</span><span class="folder-ico">📁</span><span class="tree-name">${escapeHtml(n.name)}</span>`;
        const childBox = document.createElement('div');
        childBox.className = 'file-tree-group hidden';
        if (Array.isArray(n.nodes) && n.nodes.length > 0) {
          appendNodes(childBox, n.nodes, depth + 1);
        }
        row.onclick = () => {
          const open = !childBox.classList.contains('hidden');
          childBox.classList.toggle('hidden', open);
          row.querySelector('.tree-chev').textContent = open ? '▸' : '▾';
        };
        target.appendChild(row);
        target.appendChild(childBox);
      } else {
        const spec = getFileIconSpec(n.name);
        row.innerHTML = `<span class="file-ico ${spec.cls}">${escapeHtml(spec.text)}</span><span class="tree-name">${escapeHtml(n.name)}</span>`;
        row.onclick = () => {
          document.querySelectorAll('.file-tree-row.active').forEach((r) => r.classList.remove('active'));
          row.classList.add('active');
          openWorkspaceFile(n.path);
        };
        target.appendChild(row);
      }
    });
  };

  appendNodes(treeEl, data.nodes, 1);
}

async function openWorkspaceFile(relPath) {
  const { ok, data } = await api(`/local-api/files/read?path=${encodeURIComponent(relPath)}`);
  const bcEl = el('file-viewer-breadcrumbs');
  const codeEl = el('file-viewer-code');
  const closeBtn = el('btn-close-file-viewer');

  closeBtn.classList.remove('hidden');
  const rootName = baseName(state.activeWorkspace);
  const parts = [rootName, ...relPath.split('/').filter(Boolean)];
  bcEl.innerHTML = parts
    .map((p, idx) => {
      if (idx === parts.length - 1) {
        const spec = getFileIconSpec(p);
        return `<span class="bc-file"><span class="file-ico ${spec.cls}">${escapeHtml(spec.text)}</span>${escapeHtml(p)}</span>`;
      }
      return `<span class="bc-seg">${escapeHtml(p)}</span>`;
    })
    .join('<span class="bc-sep">›</span>');

  if (!ok || !data) {
    codeEl.innerHTML = `<div class="file-viewer-empty">${escapeHtml((data && data.error) || 'Failed to read file')}</div>`;
    return;
  }

  const ext = (relPath.split('.').pop() || '').toLowerCase();
  const lines = String(data.content || '').replace(/\r\n/g, '\n').split('\n');
  const frag = document.createDocumentFragment();
  lines.forEach((line, i) => {
    const row = document.createElement('div');
    row.className = 'code-line-row';
    const ln = document.createElement('span');
    ln.className = 'code-ln';
    ln.textContent = String(i + 1);
    const code = document.createElement('span');
    code.className = 'code-text';
    code.innerHTML = highlightCodeLine(line, ext) || ' ';
    row.appendChild(ln);
    row.appendChild(code);
    frag.appendChild(row);
  });
  codeEl.innerHTML = '';
  codeEl.appendChild(frag);
}

init();
