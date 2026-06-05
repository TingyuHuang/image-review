// Minimal vanilla-JS PWA client for the cull service.
const api = {
  async list(state) {
    const r = await fetch(`/api/v1/photos?state=${state}&limit=200&sort=shot_at`);
    return (await r.json()).photos || [];
  },
  async similar(id) {
    const r = await fetch(`/api/v1/photos/${id}/similar`);
    return (await r.json()).photos || [];
  },
  act(id, action) { return fetch(`/api/v1/photos/${id}/${action}`, { method: 'POST' }); },
  undo() { return fetch('/api/v1/undo', { method: 'POST' }); },
  async stats() { return (await fetch('/api/v1/stats')).json(); },
};

let state = 'pending';
let photos = [];
let cursor = -1; // index of focused photo in loupe

const grid = document.getElementById('grid');
const loupe = document.getElementById('loupe');
const loupeImg = document.getElementById('loupeImg');
const loupeInfo = document.getElementById('loupeInfo');
const similarStrip = document.getElementById('similarStrip');
const toastEl = document.getElementById('toast');

function thumbURL(id, size) { return `/api/v1/photos/${id}/thumb?size=${size || 'grid'}`; }
function origURL(id) { return `/api/v1/photos/${id}/original`; }

function toast(msg) {
  toastEl.textContent = msg;
  toastEl.classList.remove('hidden');
  clearTimeout(toastEl._t);
  toastEl._t = setTimeout(() => toastEl.classList.add('hidden'), 1800);
}

async function refresh() {
  photos = await api.list(state);
  renderGrid();
  refreshStats();
}

function renderGrid() {
  grid.innerHTML = '';
  if (photos.length === 0) {
    grid.innerHTML = '<div style="color:#9aa0a6;padding:40px">沒有照片</div>';
    return;
  }
  photos.forEach((p, i) => {
    const card = document.createElement('div');
    card.className = 'card';
    card.onclick = () => openLoupe(i);

    if (p.thumb_status === 'ready') {
      const img = document.createElement('img');
      img.loading = 'lazy';
      img.src = thumbURL(p.id);
      card.appendChild(img);
    } else {
      const ph = document.createElement('div');
      ph.className = 'ph';
      ph.textContent = p.thumb_status === 'unsupported' ? `無預覽\n${p.filename}` : '產生縮圖中…';
      card.appendChild(ph);
    }
    if (p.similar_count > 1) {
      const b = document.createElement('div');
      b.className = 'badge';
      b.textContent = `+${p.similar_count - 1} 相似`;
      card.appendChild(b);
    }
    const tb = document.createElement('div');
    tb.className = 'typebadge';
    tb.textContent = p.media_type;
    card.appendChild(tb);

    const name = document.createElement('div');
    name.className = 'cardname';
    name.textContent = p.filename;
    card.appendChild(name);
    grid.appendChild(card);
  });
}

async function refreshStats() {
  try {
    const s = await api.stats();
    document.getElementById('stats').textContent =
      `待審 ${s.pending} · 保留 ${s.kept} · 已移除 ${s.rejected} · 縮圖佇列 ${s.thumb_queued}`;
  } catch (e) {}
}

// --- Loupe ---
async function openLoupe(i) {
  cursor = i;
  const p = photos[i];
  if (!p) return;
  loupe.classList.remove('hidden');
  loupeImg.src = p.thumb_status === 'ready' ? thumbURL(p.id, 'preview') : '';
  loupeInfo.textContent = `${p.filename} · ${p.media_type} · ${p.width}×${p.height}`;
  similarStrip.innerHTML = '';
  if (p.similar_count > 1) {
    const sims = await api.similar(p.id);
    sims.forEach(s => {
      const im = document.createElement('img');
      im.src = thumbURL(s.id);
      im.title = `${s.filename} (評分 ${s.rating})`;
      similarStrip.appendChild(im);
    });
  }
}

function closeLoupe() { loupe.classList.add('hidden'); cursor = -1; }

async function doAction(action) {
  if (cursor < 0) return;
  const p = photos[cursor];
  await api.act(p.id, action);
  const label = { keep: '已保留', skip: '已略過', remove: '已移除' }[action];
  toast(`${label}：${p.filename}`);
  // Remove from current view if it left this state.
  if (state === 'pending') {
    photos.splice(cursor, 1);
    if (cursor >= photos.length) cursor = photos.length - 1;
    renderGrid();
    refreshStats();
    if (cursor >= 0 && !loupe.classList.contains('hidden')) openLoupe(cursor);
    else closeLoupe();
  } else {
    refresh();
  }
}

document.querySelectorAll('.loupe-actions button').forEach(btn => {
  btn.onclick = () => {
    const act = btn.dataset.act;
    if (act === 'close') closeLoupe(); else doAction(act);
  };
});

document.querySelectorAll('.tabs button').forEach(btn => {
  btn.onclick = () => {
    document.querySelectorAll('.tabs button').forEach(b => b.classList.remove('active'));
    btn.classList.add('active');
    state = btn.dataset.state;
    refresh();
  };
});

document.getElementById('undoBtn').onclick = async () => {
  await api.undo();
  toast('已復原');
  refresh();
};

// --- Keyboard shortcuts ---
document.addEventListener('keydown', (e) => {
  const inLoupe = !loupe.classList.contains('hidden');
  switch (e.key.toLowerCase()) {
    case 'k': case 'p': if (inLoupe) doAction('keep'); break;
    case 's': case ' ': if (inLoupe) { e.preventDefault(); doAction('skip'); } break;
    case 'x': case 'delete': if (inLoupe) doAction('remove'); break;
    case 'u': document.getElementById('undoBtn').click(); break;
    case 'escape': if (inLoupe) closeLoupe(); break;
    case 'enter': if (!inLoupe && photos.length) openLoupe(cursor < 0 ? 0 : cursor); break;
    case 'arrowright': if (inLoupe && cursor < photos.length - 1) openLoupe(cursor + 1); break;
    case 'arrowleft': if (inLoupe && cursor > 0) openLoupe(cursor - 1); break;
  }
});

// Live stats via SSE.
try {
  const es = new EventSource('/api/v1/events');
  es.addEventListener('stats', (e) => {
    const s = JSON.parse(e.data);
    document.getElementById('stats').textContent =
      `待審 ${s.pending} · 保留 ${s.kept} · 已移除 ${s.rejected} · 縮圖佇列 ${s.thumb_queued}`;
  });
} catch (e) {}

refresh();
