/* Intercut website — interactions, live director demo and generated visuals. */
(() => {
  'use strict';

  const $ = (s, r = document) => r.querySelector(s);
  const $$ = (s, r = document) => [...r.querySelectorAll(s)];
  const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;
  const hover = matchMedia('(hover: hover)').matches;
  const clamp = (v, a, b) => Math.min(b, Math.max(a, v));
  const pad = (n) => String(n).padStart(2, '0');
  const fmt = (s) => { s = Math.max(0, Math.floor(s)); return pad(Math.floor(s / 60)) + ':' + pad(s % 60); };
  const SVG = 'http://www.w3.org/2000/svg';
  const sv = (tag, attrs, parent) => {
    const e = document.createElementNS(SVG, tag);
    for (const k in attrs) e.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(e);
    return e;
  };
  const h = (tag, cls, parent, text) => {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    if (parent) parent.appendChild(e);
    return e;
  };
  const rng = (seed) => () => {
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  const reflow = (n, cls) => { n.classList.remove(cls); void n.offsetWidth; n.classList.add(cls); };

  /* ---------------- data ---------------- */
  const PREF = { less: { w: 0.5, t: '低' }, mid: { w: 1, t: '中' }, more: { w: 2, t: '高' } };
  const DELAYS = {
    12: { dir: 6, mas: 2.5, note: '低延迟' },
    30: { dir: 16, mas: 4, note: '均衡' },
    60: { dir: 40, mas: 6, note: '优先整句' },
  };
  const casters = [
    { name: '主播甲', av: '甲', pf: '虎牙', icon: 'huya', q: '1080p', c: '#a19ec2', pref: 'more', lines: ['蓝方这波先手开得太果断了', '中路这个闪现进场，时机卡得刚好', '暴君刷新还有三十秒，两边都在找视野', '对抗路这个兵线处理我给满分', '四打五都敢接，心态是真的稳', '经济差已经拉到两千了'] },
    { name: '主播乙', av: '乙', pf: '斗鱼', icon: 'douyu', q: '1080p', c: '#dc8789', pref: 'mid', lines: ['红方其实还在等大招转好', '你看他这个走位，完全是在骗技能', '野区这个反蹲，红方早就想到了', '这把阵容后期是红方更舒服', '射手站得太靠前了，很危险', '主宰团才是真正的胜负手'] },
    { name: '主播丙', av: '丙', pf: '抖音', icon: 'douyin', q: '720p', c: '#7dad96', pref: 'mid', lines: ['打野这条路线规划得非常细', '辅助一直在给视野，功劳很大', '这个控制链接得天衣无缝', '法师的伤害已经起来了', '等一下，侧翼还有人', '这波推塔节奏没问题'] },
    { name: '主播丁', av: '丁', pf: 'B 站', icon: 'bilibili', q: '1080p', c: '#bd9976', pref: 'less', lines: ['我觉得这里可以先拿龙', '这件装备的选择很有想法', '团战位置站得很讲究', '这一波换得很值', '高地塔前一定要稳住', '比赛进入关键时刻了'] },
  ];
  casters.forEach((c, i) => { c.li = i * 2; });

  /* ---------------- schedule ---------------- */
  const R = rng(7);
  const segs = [];
  let segId = 0, now = 0, delay = 30;

  function airtime(t) {
    const a = casters.map(() => 0);
    for (const s of segs) {
      const st = Math.max(s.start, t - 120), en = Math.min(s.end, t);
      if (en > st) a[s.ci] += en - st;
    }
    return a;
  }
  function pickNext(prev, t) {
    const air = airtime(t), tot = air.reduce((x, y) => x + y, 0) || 1;
    const wsum = casters.reduce((x, c) => x + PREF[c.pref].w, 0);
    let best = 0, bs = -Infinity;
    casters.forEach((c, i) => {
      if (i === prev) return;
      const sc = PREF[c.pref].w / wsum - air[i] / tot + R() * 0.22;
      if (sc > bs) { bs = sc; best = i; }
    });
    return best;
  }
  function extend(to) {
    for (;;) {
      const last = segs[segs.length - 1], t = last ? last.end : -70;
      if (t >= to) return;
      const ci = pickNext(last ? last.ci : -1, t);
      const dur = 2.4 + R() * 3.2 + (casters[ci].pref === 'more' ? 0.8 : 0);
      segs.push({ id: ++segId, ci, start: t, end: t + dur, el: null, gone: false });
    }
  }
  function dropFrom(i) {
    for (let k = segs.length - 1; k >= i; k--) {
      if (segs[k].el) segs[k].el.remove();
      segs.splice(k, 1);
    }
  }
  function resolve() {
    const D = DELAYS[delay];
    let i = segs.length;
    while (i > 0 && segs[i - 1].start > now + D.mas) i--;
    dropFrom(i);
    extend(now + D.dir + 2);
  }

  /* ---------------- hero demo: monitor + dock + timeline ---------------- */
  const demo = $('#demo'), mon = $('#monitor');
  const cam = $('#cam'), camFace = $('#cam-face'), camName = $('#cam-name'), camPf = $('#cam-pf');
  const caption = $('#caption'), cutFlash = $('#cut-flash'), monTag = $('#mon-tag');
  const lufsBar = $('#lufs-bar'), lufsVal = $('#lufs-val');
  const strip = $('#tl-strip'), tlView = strip.parentElement, dock = $('#dock');
  const dockPill = h('li', 'dock-pill', dock);
  dockPill.setAttribute('aria-hidden', 'true');

  const monCv = $('#mon-canvas'), mctx = monCv.getContext('2d');
  let mW = 0, mH = 0, monT = 0, energy = 0.45, energyTo = 0.45, ripple = -9;
  const hexRGB = (c) => [1, 3, 5].map((i) => parseInt(c.slice(i, i + 2), 16));
  const tint = hexRGB(casters[0].c), tintTo = tint.slice();
  const tint2 = hexRGB('#dc8789'), tint2To = tint2.slice();
  const rgba = (c, a) => `rgba(${c[0] | 0},${c[1] | 0},${c[2] | 0},${clamp(a, 0, 1).toFixed(3)})`;

  function setTint(hex) {
    const n = hexRGB(hex);
    for (let k = 0; k < 3; k++) { tint2To[k] = tintTo[k]; tintTo[k] = n[k]; }
    ripple = monT;
  }
  function sizeMon() {
    const dpr = Math.min(1.5, devicePixelRatio || 1);
    mW = mon.clientWidth; mH = mon.clientHeight;
    monCv.width = Math.max(1, Math.round(mW * dpr));
    monCv.height = Math.max(1, Math.round(mH * dpr));
    mctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  }
  function drawMon(dt) {
    if (!mW || !mH) return;
    monT += dt;
    const g = mctx, w = mW, hh = mH, t = monT;
    const kc = Math.min(1, dt * 2.6), kc2 = Math.min(1, dt * 1.2);
    for (let k = 0; k < 3; k++) { tint[k] += (tintTo[k] - tint[k]) * kc; tint2[k] += (tint2To[k] - tint2[k]) * kc2; }
    energy += (energyTo - energy) * Math.min(1, dt * 7);
    g.globalCompositeOperation = 'source-over';
    g.fillStyle = '#0b0b0a';
    g.fillRect(0, 0, w, hh);
    const blob = (x, y, r, c, a) => {
      const gr = g.createRadialGradient(x, y, 0, x, y, r);
      gr.addColorStop(0, rgba(c, a));
      gr.addColorStop(1, rgba(c, 0));
      g.fillStyle = gr;
      g.fillRect(0, 0, w, hh);
    };
    blob(w * (0.3 + 0.09 * Math.sin(t * 0.21)), hh * (0.64 + 0.08 * Math.cos(t * 0.17)), w * 0.62, tint, 0.34);
    blob(w * (0.76 + 0.07 * Math.cos(t * 0.13)), hh * (0.28 + 0.09 * Math.sin(t * 0.19)), w * 0.48, tint2, 0.17);
    blob(w * 0.5, hh * 0.54, w * 0.22, tint, 0.09 + energy * 0.13);
    g.globalCompositeOperation = 'lighter';
    const N = 11, cy = hh * 0.54;
    for (let i = 0; i < N; i++) {
      const f = i / (N - 1);
      const amp = hh * (0.045 + 0.21 * energy) * (1 - f * 0.55);
      g.beginPath();
      for (let x = 0; x <= w + 4; x += 4) {
        const u = x / w, env = Math.pow(Math.sin(Math.PI * clamp(u, 0, 1)), 1.6);
        const y = cy + (f - 0.5) * hh * 0.1 + amp * env * (Math.sin(u * 6.2 + t * 1.1 + i * 0.42) * 0.6 + Math.sin(u * 13.7 - t * 1.7 + i * 0.9) * 0.26 + Math.sin(u * 2.3 + t * 0.4 + i) * 0.45);
        if (x === 0) g.moveTo(x, y); else g.lineTo(x, y);
      }
      const mix = tint.map((v) => v + (240 - v) * (1 - f) * 0.4);
      g.strokeStyle = rgba(mix, (0.06 + 0.3 * (1 - f)) * (0.52 + energy * 0.48));
      g.lineWidth = 0.7 + 1.5 * (1 - f);
      g.stroke();
    }
    const age = t - ripple;
    if (age >= 0 && age < 1.5) {
      const p = age / 1.5, e = 1 - Math.pow(1 - p, 3);
      g.beginPath();
      g.arc(w / 2, cy, w * (0.04 + 0.55 * e), 0, 6.2832);
      g.strokeStyle = rgba(tint, 0.45 * (1 - p));
      g.lineWidth = 1.2;
      g.stroke();
    }
    g.globalCompositeOperation = 'source-over';
  }

  casters.forEach((c, i) => {
    const li = h('li', 'dock-item', dock);
    li.style.setProperty('--c', c.c);
    li.tabIndex = 0;
    li.setAttribute('role', 'button');
    li.setAttribute('aria-label', `${c.name}，点按切换出场偏好`);
    li.innerHTML = `<span class="av">${c.av}</span><span class="nm"><b>${c.name}</b><small><img class="pfi" src="assets/platforms/${c.icon}.svg" alt="">${c.pf} · ${c.q}</small></span><span class="vu">${'<i></i>'.repeat(5)}</span><span class="pr"></span>`;
    c.dockEl = li;
    c.vu = $$('.vu i', li);
    c.prEl = $('.pr', li);
    const cycle = () => setPref(i, { less: 'mid', mid: 'more', more: 'less' }[c.pref]);
    li.addEventListener('click', cycle);
    li.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); cycle(); } });
  });

  const labels = $('#tl-labels');
  casters.forEach((c) => { h('span', '', labels, c.name).style.setProperty('--c', c.c); });

  /* ---------------- preferences & delay ---------------- */
  const prefsEl = $('#prefs');
  casters.forEach((c, i) => {
    const row = h('div', 'pref-row', prefsEl);
    row.style.setProperty('--c', c.c);
    h('span', 'pref-av', row, c.av);
    h('span', 'pref-nm', row, c.name);
    const sg = h('span', 'pref-seg', row);
    sg.setAttribute('role', 'radiogroup');
    sg.setAttribute('aria-label', `${c.name} 出场偏好`);
    c.prefBtns = {};
    ['less', 'mid', 'more'].forEach((k) => {
      const b = h('button', '', sg, PREF[k].t);
      b.type = 'button';
      b.setAttribute('role', 'radio');
      b.addEventListener('click', () => setPref(i, k));
      c.prefBtns[k] = b;
    });
  });
  const shareBar = h('div', 'share', prefsEl), legend = h('div', 'share-legend', prefsEl);
  casters.forEach((c) => {
    c.shareEl = h('i', '', shareBar);
    c.shareEl.style.setProperty('--c', c.c);
    c.legEl = h('span', '', legend);
  });

  function renderPrefs() {
    const wsum = casters.reduce((x, c) => x + PREF[c.pref].w, 0);
    casters.forEach((c) => {
      for (const k in c.prefBtns) {
        const on = k === c.pref;
        c.prefBtns[k].classList.toggle('on', on);
        c.prefBtns[k].setAttribute('aria-checked', String(on));
      }
      c.shareEl.style.setProperty('--f', PREF[c.pref].w);
      c.legEl.textContent = `${c.name} ${Math.round((PREF[c.pref].w / wsum) * 100)}%`;
      c.prEl.textContent = PREF[c.pref].t;
      c.prEl.className = 'pr ' + c.pref;
    });
  }
  function setPref(i, p) {
    if (casters[i].pref === p) return;
    casters[i].pref = p;
    renderPrefs();
    resolve();
  }

  const AHEAD_PCT = 1.5;
  function placePill(seg) {
    const pill = $('.seg-pill', seg), b = $('button[aria-checked="true"]', seg);
    if (!pill || !b) return;
    pill.style.setProperty('--x', b.offsetLeft + 'px');
    pill.style.setProperty('--w', b.offsetWidth + 'px');
  }
  function setDelay(d) {
    delay = d;
    const D = DELAYS[d];
    $$('#delay, #delay2').forEach((seg) => {
      $$('button', seg).forEach((b) => b.setAttribute('aria-checked', String(+b.dataset.delay === d)));
      placePill(seg);
    });
    $('#ctl-note').textContent = D.note;
    monTag.textContent = `节目 · 延迟 ${d} s`;
    $('#tl-ahead-label').textContent = `前瞻 ${D.dir} s`;
    $('#tl-ahead').style.setProperty('--aw', D.dir * AHEAD_PCT + '%');
    $('#m-dir').style.setProperty('--w', (D.dir / 40) * 100 + '%');
    $('#m-mas').style.setProperty('--w', (D.mas / 6) * 100 + '%');
    $('#m-dir-v').textContent = D.dir + ' s';
    $('#m-mas-v').textContent = D.mas + ' s';
    resolve();
  }
  $$('#delay button, #delay2 button').forEach((b) => b.addEventListener('click', () => setDelay(+b.dataset.delay)));

  /* ---------------- timeline + coherent voice signal ---------------- */
  let pps = 10, tlW = 0, paused = false, cur = null;
  let capLine = '', capShown = 0, capStart = 0, capDur = 1;
  let vuAcc = 0, loudAcc = 0, jitterAcc = 0, scoreAcc = 0;
  const scoreL = $('#score-l'), scoreR = $('#score-r'), demoClock = $('#demo-clock'), ctlTime = $('#ctl-time');

  function placeBlk(s, isNew) {
    if (!s.el) {
      s.el = h('i', 'blk' + (isNew ? ' new' : ''), strip);
      s.el.style.setProperty('--c', casters[s.ci].c);
    }
    s.el.style.left = (s.start * pps).toFixed(1) + 'px';
    s.el.style.width = Math.max(2, (s.end - s.start) * pps - 2).toFixed(1) + 'px';
    s.el.style.top = s.ci * 16 + 'px';
  }
  function layoutTl() {
    tlW = tlView.clientWidth;
    pps = tlW * 0.015;
    segs.forEach((s) => { if (s.el) placeBlk(s, false); });
  }
  function voiceEnv(t, s) {
    const u = clamp((t - s.start) / Math.max(0.4, s.end - s.start), 0, 1);
    const gate = clamp(u / 0.08, 0, 1) * clamp((1 - u) / 0.14, 0, 1);
    const syll = 0.56 + 0.24 * Math.sin(t * 11.4 + s.id) + 0.16 * Math.sin(t * 19.7 + s.ci * 2.1) + 0.1 * Math.cos(t * 5.2 - s.id);
    return clamp(gate * syll, 0.06, 1);
  }
  function onCut(s, flash) {
    const c = casters[s.ci];
    casters.forEach((k, i) => k.dockEl.classList.toggle('on', i === s.ci));
    dockPill.style.setProperty('--y', s.ci * 42 + 'px');
    dockPill.style.setProperty('--c', c.c);
    mon.style.setProperty('--tint', c.c);
    camFace.textContent = c.av;
    camFace.style.setProperty('--c', c.c);
    camName.textContent = c.name;
    camPf.innerHTML = `<img class="pfi" src="assets/platforms/${c.icon}.svg" alt="">${c.pf}`;
    reflow(cam, 'swap');
    setTint(c.c);
    if (flash) {
      reflow(cutFlash, 'on');
      monTag.classList.add('pulse');
      setTimeout(() => monTag.classList.remove('pulse'), 420);
    }
    capLine = c.lines[c.li++ % c.lines.length];
    capShown = 0;
    capStart = now;
    capDur = Math.max(1.2, (s.end - now) * 0.82);
    caption.textContent = '';
  }
  function updateDemo(dt) {
    const D = DELAYS[delay];
    extend(now + D.dir + 2);
    while (segs.length && segs[0].end < now - 75) { if (segs[0].el) segs[0].el.remove(); segs.shift(); }

    jitterAcc += dt;
    if (jitterAcc > 3.2) {
      jitterAcc = 0;
      const last = segs[segs.length - 1];
      if (last && last.start > now + D.mas + 2) { dropFrom(segs.length - 1); extend(now + D.dir + 2); }
    }
    for (const s of segs) {
      const visible = s.end > now - 26;
      if (visible && !s.el && !s.gone) placeBlk(s, s.start > now);
      else if (!visible && s.el) { s.el.remove(); s.el = null; s.gone = true; }
      if (s.el) s.el.classList.toggle('tent', s.start > now + D.mas);
    }
    strip.style.transform = `translate3d(${(tlW * 0.36 - now * pps).toFixed(1)}px,0,0)`;

    const sp = segs.find((s) => s.start <= now && now < s.end);
    if (sp && sp !== cur) { onCut(sp, cur !== null); cur = sp; }

    const n = Math.floor(clamp((now - capStart) / capDur, 0, 1) * capLine.length);
    while (capShown < n) h('span', '', caption, capLine[capShown++]);

    vuAcc += dt;
    if (vuAcc > 0.075 && cur) {
      vuAcc = 0;
      const env = voiceEnv(now, cur);
      energyTo = env;
      camFace.style.setProperty('--talk', env.toFixed(2));
      casters.forEach((c, i) => {
        const talk = i === cur.ci;
        c.vu.forEach((b, j) => {
          const band = 1 - Math.abs(j - 1.7) * 0.16;
          const v = talk
            ? clamp(env * band + Math.sin(now * (14 + j * 4.3) + i) * 0.14, 0.08, 1)
            : 0.04 + 0.08 * (0.5 + 0.5 * Math.sin(now * (3 + j) + i * 2));
          b.style.setProperty('--h', v.toFixed(2));
        });
      });
    }
    loudAcc += dt;
    if (loudAcc > 0.28 && cur) {
      loudAcc = 0;
      const env = voiceEnv(now, cur);
      const mastered = -14.35 + env * 0.52;
      lufsBar.style.setProperty('--l', clamp(0.68 + env * 0.06, 0.62, 0.76).toFixed(3));
      lufsVal.textContent = mastered.toFixed(1) + ' LUFS';
    }
    scoreAcc += dt;
    if (scoreAcc > 17) {
      scoreAcc = 0;
      const el = Math.random() < 0.55 ? scoreL : scoreR;
      el.textContent = +el.textContent + 1;
    }
    demoClock.textContent = fmt(768 + now);
    ctlTime.textContent = fmt(now);
  }
  $('#play').addEventListener('click', (e) => {
    paused = !paused;
    demo.classList.toggle('paused', paused);
    e.currentTarget.setAttribute('aria-label', paused ? '播放' : '暂停');
  });

  /* ---------------- export card ---------------- */
  const range = $('#exp-range'), expStrip = $('#exp-strip');
  function renderExport(animate) {
    const len = +range.value;
    $('#exp-v').textContent = len;
    range.style.setProperty('--v', ((len - 1) / 59) * 100 + '%');
    const t0 = now - len;
    const parts = segs
      .filter((s) => s.end > t0 && s.start < now)
      .map((s) => ({ ci: s.ci, d: Math.min(s.end, now) - Math.max(s.start, t0) }));
    expStrip.textContent = '';
    parts.forEach((p) => {
      const i = h('i', '', expStrip);
      i.style.setProperty('--f', p.d.toFixed(2));
      i.style.setProperty('--c', casters[p.ci].c);
      if (!animate) i.style.animation = 'none';
      if (p.d / len > 0.12) i.textContent = casters[p.ci].name;
    });
    $('#exp-size').textContent = len + ' s';
    $('#exp-segs').textContent = parts.length + ' 段';
  }
  range.addEventListener('input', () => renderExport(false));

  /* ---------------- generated visuals (merged SVG paths) ---------------- */
  let seam = null;
  (function buildSeam() {
    const svg = $('#seam-svg');
    const defs = sv('defs', {}, svg);
    const clipR = sv('rect', { x: 0, y: 0, width: 0, height: 140 }, sv('clipPath', { id: 'seamClip' }, defs));
    sv('rect', { class: 'band', x: 150, y: 18, width: 50, height: 104, rx: 5 }, svg);
    sv('rect', { class: 'band vad', x: 200, y: 18, width: 50, height: 104, rx: 5 }, svg);
    sv('text', { class: 'band-t', x: 175, y: 12 }, svg).textContent = '句末停顿';
    sv('text', { class: 'band-t', x: 225, y: 12 }, svg).textContent = '开口预留';
    const dMap = { a: '', air: '', b: '' }, r = rng(3);
    for (let i = 0; i < 80; i++) {
      const x = i * 5 + 2.5;
      let type, env;
      if (x < 150) { type = 'a'; env = x > 118 ? clamp((150 - x) / 32, 0.15, 1) : 1; }
      else if (x < 250) { type = 'air'; env = 0.05 + r() * 0.05; }
      else { type = 'b'; env = x < 282 ? clamp((x - 250) / 32, 0.15, 1) : 1; }
      const hh = Math.max(2, (type === 'air' ? env * 96 : Math.max(0.08, env * (0.35 + 0.65 * Math.abs(Math.sin(i * 1.37) * Math.cos(i * 0.53)))) * 96) - 3.2);
      dMap[type] += `M${x.toFixed(1)} ${(70 - hh / 2).toFixed(1)}v${hh.toFixed(1)}`;
    }
    const dim = sv('g', { class: 'dim' }, svg);
    const lit = sv('g', { class: 'lit', 'clip-path': 'url(#seamClip)' }, svg);
    for (const g of [dim, lit]) for (const k of ['a', 'air', 'b']) sv('path', { class: 'sb ' + k, d: dMap[k] }, g);
    sv('line', { class: 'cut', x1: 200, y1: 18, x2: 200, y2: 122 }, svg);
    sv('text', { class: 'cut-t', x: 200, y: 136 }, svg).textContent = '切点';
    const head = sv('line', { class: 'head', x1: 0, y1: 16, x2: 0, y2: 124 }, svg);
    seam = { clipR, head };
  })();
  function updateSeam(t) {
    const x = (clamp((t % 7.2) / 6, 0, 1) * 400).toFixed(1);
    seam.clipR.setAttribute('width', x);
    seam.head.setAttribute('x1', x);
    seam.head.setAttribute('x2', x);
  }

  function renderLoud(sel, w, target, cuts, order, offs, seed, amp, full) {
    const svg = $(sel), r = rng(seed);
    let raw = '', mst = '';
    for (let x = 0; x <= w; x += w / 250) {
      let k = 0;
      while (k < cuts.length - 2 && x >= cuts[k + 1]) k++;
      const yr = target + offs[order[k]] + (Math.sin(x * 0.09 / (w / 1000)) * 8 + Math.sin(x * 0.031 / (w / 1000) + k) * 10 + (r() - 0.5) * 10) * amp;
      const ym = target + (yr - target) * 0.06 + (r() - 0.5) * 3 * amp;
      raw += (raw ? 'L' : 'M') + x.toFixed(1) + ' ' + yr.toFixed(1);
      mst += (mst ? 'L' : 'M') + x.toFixed(1) + ' ' + ym.toFixed(1);
    }
    if (full) {
      order.forEach((ci, k) => sv('rect', { class: 'lband', x: cuts[k], y: 0, width: cuts[k + 1] - cuts[k], height: 260, fill: casters[ci].c }, svg));
      cuts.slice(1, -1).forEach((x) => sv('line', { class: 'lcut', x1: x, y1: 0, x2: x, y2: 260 }, svg));
      sv('line', { class: 'ltgt', x1: 0, y1: target, x2: w, y2: target }, svg);
      sv('path', { class: 'lraw', d: raw }, svg);
      sv('path', { class: 'lmst', d: mst }, svg);
    } else {
      sv('line', { class: 'lt', x1: 0, y1: target, x2: w, y2: target }, svg);
      sv('path', { class: 'lr', d: raw }, svg);
      sv('path', { class: 'lm', d: mst, pathLength: 1 }, svg);
    }
  }
  renderLoud('#loudness', 1000, 130, [0, 170, 330, 520, 640, 820, 1000], [0, 1, 2, 0, 3, 1], [-52, 56, -20, 32], 11, 1.2, true);
  renderLoud('#viz-loud', 240, 55, [0, 62, 128, 184, 240], [0, 1, 2, 3], [-26, 26, -10, 16], 5, 0.5, false);

  (function buildHowViz() {
    const vad = $('#viz-vad'), spans = [[6, 78], [94, 150], [166, 234]], r = rng(5);
    for (let x = 2; x < 238; x += 4) {
      const on = spans.some(([a, b]) => x >= a && x <= b);
      const hh = on ? 14 + Math.abs(Math.sin(x * 0.21) * Math.cos(x * 0.07)) * 44 + r() * 8 : 2 + r() * 4;
      const rc = sv('rect', { class: 'v' + (on ? ' sp' : ''), x: x - 1.2, y: 46 - hh / 2, width: 2.4, height: hh, rx: 1.2 }, vad);
      if (on) rc.style.setProperty('--dl', (-(x % 28) / 20).toFixed(2) + 's');
    }
    [86, 158].forEach((x) => {
      sv('line', { class: 'bd', x1: x, y1: 10, x2: x, y2: 84 }, vad);
      sv('text', { class: 'bt', x, y: 6 }, vad).textContent = '句末';
    });
    spans.forEach(([a, b]) => sv('line', { class: 'seg-line', x1: a, y1: 94, x2: b, y2: 94 }, vad));

    const plan = $('#viz-plan');
    const rows = casters.map((c) => { const d = h('div', 'prow', plan); d.style.setProperty('--c', c.c); return d; });
    h('span', '', h('i', 'pcommit', plan), '提交线');
    [[0, 0, 11], [1, 11, 22], [2, 22, 30], [0, 30, 42], [3, 42, 55], [1, 55, 68], [2, 68, 80], [0, 80, 92], [3, 92, 100]].forEach(([ci, a, b]) => {
      const blk = h('i', 'pb' + (a >= 42 ? ' t' : ''), rows[ci]);
      blk.style.left = a + '%';
      blk.style.width = `calc(${b - a}% - 2px)`;
      if (a >= 42) blk.style.animationDelay = (-a / 40).toFixed(2) + 's';
    });
  })();

  /* ---------------- how: sticky stepper + click to focus ---------------- */
  const steps = $$('.step'), vizs = $$('.viz');
  const howNum = $('#how-num'), howName = $('#how-name'), howRail = $('#how-rail');
  let curStep = -1;
  function setStep(i) {
    if (i === curStep) return;
    curStep = i;
    steps.forEach((s, k) => s.classList.toggle('active', k === i));
    vizs.forEach((v) => v.classList.toggle('is-on', +v.dataset.viz === i + 1));
    howNum.textContent = pad(i + 1);
    reflow(howNum, 'tick');
    howName.textContent = steps[i].dataset.name;
    howRail.style.setProperty('--p', ((i + 1) / steps.length).toFixed(4));
  }
  steps.forEach((s, i) => {
    const pick = () => {
      setStep(i);
      if (innerWidth > 1080) goTo(s.getBoundingClientRect().top + scrollY - innerHeight * 0.36);
    };
    s.addEventListener('click', pick);
    s.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); pick(); } });
  });
  setStep(0);

  /* ---------------- align lanes (8 paths instead of 700 rects) ---------------- */
  const lanesBody = $('#lanes-body'), lock = $('#lock');
  const laneDefs = [
    { name: '官方', role: '参考源', c: '#d9d7cd' },
    { name: '主播甲', role: '虎牙 · 二路', c: casters[0].c },
    { name: '主播乙', role: '斗鱼 · 二路', c: casters[1].c },
    { name: '主播丙', role: '抖音 · 二路', c: casters[2].c },
  ];
  const UNIT = 37.5, events = [-160, -60, 40, 98, 152, 214, 266, 360, 440];
  const laneRows = laneDefs.map((L, idx) => {
    const row = h('div', 'lane-row', lanesBody);
    row.style.setProperty('--c', L.c);
    const nm = h('div', 'lane-name', row);
    h('i', '', nm);
    const t = h('span', '', nm);
    h('b', '', t, L.name);
    h('small', '', t, L.role);
    const svg = sv('svg', { viewBox: '0 0 300 36', preserveAspectRatio: 'none' }, h('div', 'lane-track', row));
    const g = sv('g', { class: 'lane-wave' }, svg);
    let dBase = '', dPeak = '';
    const r = rng(20 + idx);
    for (let u = -200; u < 500; u += 4) {
      let e = 0;
      for (const ev of events) e += Math.exp(-((u - ev) ** 2) / 90);
      const hh = clamp(3 + r() * 5 + e * 26, 2, 32) - 2;
      const seg = `M${u} ${(18 - hh / 2).toFixed(1)}v${Math.max(0.5, hh).toFixed(1)}`;
      if (e > 0.45) dPeak += seg; else dBase += seg;
    }
    sv('path', { d: dBase }, g);
    sv('path', { class: 'peak', d: dPeak }, g);
    return { g, off: h('span', 'lane-off', row, idx === 0 ? '参考' : ''), val: 0, ref: idx === 0, tw: 0 };
  });
  const easeOut = (p) => 1 - Math.pow(1 - p, 5);
  function setOffset(L, o, dur) {
    L.g.style.setProperty('--t', dur + 's');
    L.g.style.transform = `translateX(${(o * UNIT).toFixed(2)}px)`;
    const from = L.val, t0 = performance.now(), id = ++L.tw;
    const step = (t) => {
      if (id !== L.tw) return;
      const p = clamp((t - t0) / (dur * 1000), 0, 1);
      L.val = from + (o - from) * easeOut(p);
      L.off.textContent = (L.val >= 0 ? '+' : '−') + Math.abs(L.val).toFixed(2) + ' s';
      if (p < 1) requestAnimationFrame(step);
    };
    requestAnimationFrame(step);
  }
  const LR = rng(99);
  laneRows.forEach((L) => { if (!L.ref) setOffset(L, (LR() * 2 - 1) * 3.4, 0.01); });
  lock.classList.add('off');
  lock.textContent = '对齐中';
  function lanesCycle(first) {
    if (!vis.lanes) { setTimeout(() => lanesCycle(first), 600); return; }
    if (!first) {
      lock.classList.add('off');
      lock.textContent = '对齐中';
      laneRows.forEach((L) => { if (!L.ref) setOffset(L, (LR() * 2 - 1) * 3.6, 0.7); });
    }
    setTimeout(() => {
      laneRows.forEach((L) => { if (!L.ref) setOffset(L, (LR() - 0.5) * 0.06, 1.8); });
      setTimeout(() => { lock.classList.remove('off'); lock.textContent = '已锁定'; }, 1650);
    }, first ? 500 : 1500);
    setTimeout(() => lanesCycle(false), 8200);
  }

  /* ---------------- visibility, headlines, reveal ---------------- */
  const vis = { hero: true, seam: false, lanes: false, exp: false, mq: false };
  const vio = new IntersectionObserver((es) => es.forEach((e) => { vis[e.target.dataset.vis] = e.isIntersecting; }), { threshold: 0 });
  [['#demo', 'hero'], ['.seam', 'seam'], ['#lanes', 'lanes'], ['.export-card', 'exp'], ['.marquee', 'mq']].forEach(([s, k]) => {
    const n = $(s);
    if (n) { n.dataset.vis = k; vio.observe(n); }
  });

  $$('.display:not(.manifesto)').forEach((d) => {
    d.innerHTML = d.innerHTML.split(/<br\s*\/?>/i).map((p, i) => `<span class="ln" style="--li:${i}"><span>${p.trim()}</span></span>`).join('');
  });
  const mcs = [], mfEl = $('.manifesto');
  if (mfEl) {
    (function split(node) {
      [...node.childNodes].forEach((n) => {
        if (n.nodeType === 3) {
          const frag = document.createDocumentFragment();
          for (const chr of n.textContent) {
            if (!chr.trim()) { frag.appendChild(document.createTextNode(chr)); continue; }
            const sp = h('span', 'mc', frag, chr);
            sp.setAttribute('aria-hidden', 'true');
            mcs.push(sp);
          }
          n.replaceWith(frag);
        } else if (n.nodeType === 1 && n.tagName !== 'BR') split(n);
      });
    })(mfEl);
  }
  $$('.display').forEach((d) => { const r = d.closest('.reveal'); if (r) r.classList.add('hr'); });
  $$('.hr').forEach((r) => [...r.children].filter((c) => !c.classList.contains('display')).forEach((c, i) => c.style.setProperty('--ci', i)));

  function countUp(b) {
    const to = +b.dataset.count, dec = +b.dataset.dec || 0, pre = b.dataset.prefix || '';
    const t0 = performance.now();
    const step = (t) => {
      const p = clamp((t - t0) / 1600, 0, 1);
      let s = (to * (1 - Math.pow(1 - p, 4))).toFixed(dec);
      if (/^-0(\.0+)?$/.test(s)) s = s.slice(1);
      b.textContent = pre + s;
      if (p < 1) requestAnimationFrame(step);
    };
    requestAnimationFrame(step);
  }
  const rio = new IntersectionObserver((es) => es.forEach((e) => {
    if (!e.isIntersecting) return;
    const n = e.target;
    rio.unobserve(n);
    n.classList.add('in');
    const cnt = $('[data-count]', n);
    if (cnt) countUp(cnt);
    if (n.classList.contains('export-card')) renderExport(true);
    const d = parseFloat(n.style.getPropertyValue('--d')) || 0;
    setTimeout(() => { n.classList.remove('reveal'); n.style.removeProperty('--d'); }, 1300 + d * 1000);
  }), { threshold: 0.14, rootMargin: '0px 0px -6% 0px' });
  $$('.reveal').forEach((n) => {
    const sib = [...n.parentElement.children].filter((x) => x.classList.contains('reveal'));
    if (sib.length > 1) n.style.setProperty('--d', (sib.indexOf(n) * 0.08).toFixed(2) + 's');
    rio.observe(n);
  });

  /* ---------------- nav pill + scroll state ---------------- */
  const nav = $('#nav'), navProg = $('#nav-progress'), navPill = $('#nav-pill');
  const navLinksEl = $('.nav-links'), links = $$('.nav-links a');
  const linkSecs = links.map((a) => $(a.getAttribute('href')));
  const heroCopy = $('.hero-copy');
  let secPos = [], stepPos = [], docMax = 0, vh = innerHeight, mfTop = 0;
  let lastY = -1, navScrolled = null, navAct = -2, navHover = -1, mfLit = -1, heroK = -1, parallax = false;

  function placeNavPill(idx) {
    if (!navPill) return;
    const a = links[idx];
    if (!a || !a.offsetWidth) { navPill.classList.remove('on'); return; }
    navPill.style.setProperty('--x', a.offsetLeft + 'px');
    navPill.style.setProperty('--w', a.offsetWidth + 'px');
    navPill.classList.add('on');
  }
  if (hover && navLinksEl) {
    links.forEach((a, i) => a.addEventListener('pointerenter', () => { navHover = i; placeNavPill(i); }));
    navLinksEl.addEventListener('pointerleave', () => { navHover = -1; placeNavPill(navAct); });
  }

  function measure() {
    const sy = scrollY;
    vh = innerHeight;
    const top = (n) => n.getBoundingClientRect().top + sy;
    secPos = linkSecs.map((n) => (n ? [top(n), n.offsetHeight] : null));
    stepPos = steps.map(top);
    docMax = Math.max(0, document.documentElement.scrollHeight - vh);
    if (mfEl) mfTop = top(mfEl);
    const px = !reduce && innerWidth > 1180;
    if (!px && parallax) { heroCopy.style.transform = ''; heroCopy.style.opacity = ''; }
    parallax = px;
    heroK = -1;
    lastY = -1;
    placeNavPill(navHover >= 0 ? navHover : navAct);
  }
  function onScroll(y) {
    const sc = y > 8;
    if (sc !== navScrolled) { navScrolled = sc; nav.classList.toggle('scrolled', sc); }
    navProg.style.transform = `scaleX(${docMax > 0 ? clamp(y / docMax, 0, 1).toFixed(4) : 0})`;
    const mid = y + vh * 0.42;
    let act = -1;
    secPos.forEach((p, i) => { if (p && p[0] <= mid && p[0] + p[1] > mid) act = i; });
    if (act !== navAct) {
      navAct = act;
      links.forEach((a, i) => a.classList.toggle('active', i === act));
      if (navHover < 0) placeNavPill(act);
    }
    let best = 0, bd = Infinity;
    stepPos.forEach((t, i) => { const d = Math.abs(t - y + 110 - vh * 0.5); if (d < bd) { bd = d; best = i; } });
    setStep(best);
    if (parallax) {
      const k = Math.min(y, vh * 1.2);
      if (k !== heroK) {
        heroK = k;
        heroCopy.style.transform = `translate3d(0,${(k * 0.18).toFixed(1)}px,0)`;
        heroCopy.style.opacity = (1 - clamp(k / (vh * 0.85), 0, 1) * 0.8).toFixed(3);
      }
    }
    if (mcs.length) {
      const n = reduce ? mcs.length : Math.round(clamp((y + vh * 0.8 - mfTop) / (vh * 0.42), 0, 1) * mcs.length);
      if (n !== mfLit) { mfLit = n; mcs.forEach((c, i) => c.classList.toggle('on', i < n)); }
    }
  }

  /* ---------------- anchor smooth jump (native wheel untouched) ---------------- */
  let tween = null;
  const stopJump = () => { tween = null; };
  addEventListener('wheel', stopJump, { passive: true });
  addEventListener('pointerdown', stopJump, { passive: true });
  addEventListener('keydown', stopJump);
  function goTo(y) {
    y = clamp(y, 0, Math.max(0, document.documentElement.scrollHeight - innerHeight));
    if (reduce) { scrollTo(0, y); return; }
    tween = { from: scrollY, to: y, t: 0, dur: clamp(Math.abs(y - scrollY) / 2600, 0.65, 1.35) };
  }
  $$('a[href^="#"]').forEach((a) => a.addEventListener('click', (e) => {
    const id = a.getAttribute('href');
    const t = id.length > 1 && id !== '#top' ? $(id) : null;
    if (id !== '#top' && !t) return;
    e.preventDefault();
    navHover = -1;
    a.blur();
    goTo(t ? t.getBoundingClientRect().top + scrollY - 76 : 0);
  }));

  /* ---------------- velocity marquee ---------------- */
  const mqRows = $$('.mq-row').map((row) => ({ row, set: $('.mq-set', row), dir: +row.dataset.dir || 1, x: 0, w: 1 }));
  let vel = 0;
  function mqLayout() {
    mqRows.forEach((M) => {
      $$('.mq-set.clone', M.row).forEach((n) => n.remove());
      M.w = M.set.offsetWidth || 1;
      const n = Math.ceil(innerWidth / M.w) + 1;
      for (let i = 0; i < n; i++) { const c = M.set.cloneNode(true); c.classList.add('clone'); M.row.appendChild(c); }
    });
  }
  function mqStep(dt) {
    const sp = 64 + vel * 0.24, skew = clamp(-vel * 0.0028, -7, 7).toFixed(2);
    mqRows.forEach((M) => {
      M.x = (M.x - M.dir * sp * dt) % M.w;
      if (M.x > 0) M.x -= M.w;
      M.row.style.transform = `translate3d(${M.x.toFixed(2)}px,0,0) skewX(${skew}deg)`;
    });
  }

  /* ---------------- pointer niceties + links + copy ---------------- */
  if (hover && !reduce) {
    demo.addEventListener('pointermove', (e) => {
      const r = demo.getBoundingClientRect();
      const x = (e.clientX - r.left) / r.width, y = (e.clientY - r.top) / r.height;
      demo.style.setProperty('--rx', ((0.5 - y) * 5).toFixed(2) + 'deg');
      demo.style.setProperty('--ry', ((x - 0.5) * 7).toFixed(2) + 'deg');
      demo.style.setProperty('--mx', (x * 100).toFixed(1) + '%');
      demo.style.setProperty('--my', (y * 100).toFixed(1) + '%');
      demo.style.setProperty('--glare', 1);
    });
    demo.addEventListener('pointerleave', () => {
      demo.style.setProperty('--rx', '0deg');
      demo.style.setProperty('--ry', '0deg');
      demo.style.setProperty('--glare', 0);
    });
    $$('.magnetic').forEach((b) => {
      b.addEventListener('pointermove', (e) => {
        const r = b.getBoundingClientRect();
        b.style.transform = `translate(${((e.clientX - (r.left + r.width / 2)) * 0.18).toFixed(1)}px,${((e.clientY - (r.top + r.height / 2)) * 0.28).toFixed(1)}px)`;
      });
      b.addEventListener('pointerleave', () => { b.style.transform = ''; });
    });
  }
  $$('.card').forEach((c) => c.addEventListener('pointermove', (e) => {
    const r = c.getBoundingClientRect();
    c.style.setProperty('--mx', (e.clientX - r.left).toFixed(0) + 'px');
    c.style.setProperty('--my', (e.clientY - r.top).toFixed(0) + 'px');
  }));

  const repoMeta = $('meta[name="intercut-repo"]');
  const REPO = ((repoMeta && repoMeta.content) || 'https://github.com/azurenigmas/intercut').replace(/\/+$/, '');
  $$('[data-gh]').forEach((a) => { a.href = REPO + a.dataset.gh; });

  const copyBtn = $('#copy');
  copyBtn.addEventListener('click', async () => {
    const txt = 'python scripts/gen-winres.py\nCGO_ENABLED=0 go run ./cmd/intercut -silent';
    try { await navigator.clipboard.writeText(txt); } catch {
      const ta = h('textarea', '', document.body, txt);
      ta.select();
      document.execCommand('copy');
      ta.remove();
    }
    copyBtn.classList.add('done');
    $('span', copyBtn).textContent = '已复制';
    setTimeout(() => { copyBtn.classList.remove('done'); $('span', copyBtn).textContent = '复制'; }, 1800);
  });

  /* ---------------- starfield: adaptive frame pacing ---------------- */
  const cv = $('#starfield'), ctx = cv.getContext('2d');
  const COLORS = ['#ece9df', '#bcb9dc', '#e8aaac'], LZ = [0.22, 0.56, 0.88];
  let layers = [], twinkle = [], cw = 0, ch = 0;
  let mx = 0, my = 0, smx = 0, smy = 0, shoot = null, nextShoot = 5, starAcc = 0;
  const SR = rng(42);

  function sizeStars() {
    const dpr = Math.min(1.5, devicePixelRatio || 1);
    cw = innerWidth; ch = innerHeight;
    cv.width = Math.round(cw * dpr); cv.height = Math.round(ch * dpr);
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    layers = LZ.map((z) => {
      const c = document.createElement('canvas');
      c.width = cv.width; c.height = cv.height;
      const g = c.getContext('2d');
      g.setTransform(dpr, 0, 0, dpr, 0, 0);
      return { c, g, z };
    });
    twinkle = [];
    const r = rng(42), n = Math.round((cw * ch) / 5200);
    for (let i = 0; i < n; i++) {
      const z = r(), k = r();
      const st = { x: r() * cw, y: r() * ch, z, s: 0.35 + z * z * 1.6, a: 0.16 + z * 0.62, tw: 0.4 + r() * 2.2, ph: r() * 6.283, hue: k < 0.1 ? 1 : k < 0.15 ? 2 : 0 };
      if (st.s > 1.3) { twinkle.push(st); continue; }
      const L = layers[z < 0.4 ? 0 : z < 0.72 ? 1 : 2];
      L.g.globalAlpha = st.a * 0.78;
      L.g.fillStyle = COLORS[st.hue];
      L.g.fillRect(st.x, st.y, st.s, st.s);
    }
  }
  function blit(L, ox, oy) {
    ox = Math.round(((ox % cw) + cw) % cw);
    oy = Math.round(((oy % ch) + ch) % ch);
    for (const dx of [ox - cw, ox]) for (const dy of [oy - ch, oy]) {
      if (dx + cw > 0 && dy + ch > 0 && dx < cw && dy < ch) ctx.drawImage(L.c, dx, dy, cw, ch);
    }
  }
  function drawStars(t, dt) {
    ctx.clearRect(0, 0, cw, ch);
    const k = Math.min(1, dt * 3.5);
    smx += (mx - smx) * k;
    smy += (my - smy) * k;
    const sy = scrollY;
    ctx.globalAlpha = 1;
    for (const L of layers) blit(L, -smx * L.z * 22, -sy * (0.03 + L.z * 0.14) - smy * L.z * 16);
    for (const s of twinkle) {
      let y = (s.y - sy * (0.03 + s.z * 0.14) - smy * s.z * 16) % ch; if (y < 0) y += ch;
      let x = (s.x - smx * s.z * 22) % cw; if (x < 0) x += cw;
      const a = s.a * (0.55 + 0.45 * Math.sin(t * s.tw + s.ph));
      ctx.fillStyle = COLORS[s.hue];
      ctx.globalAlpha = a * 0.16;
      ctx.beginPath(); ctx.arc(x, y, s.s * 3.2, 0, 6.283); ctx.fill();
      ctx.globalAlpha = a;
      ctx.beginPath(); ctx.arc(x, y, s.s * 0.75, 0, 6.283); ctx.fill();
    }
    if (!shoot && t > nextShoot) {
      shoot = { x: cw * (0.35 + SR() * 0.6), y: ch * SR() * 0.35, vx: -(520 + SR() * 260), vy: 210 + SR() * 120, life: 0 };
    }
    if (shoot) {
      shoot.life += dt;
      const p = shoot.life / 1.1;
      const x = shoot.x + shoot.vx * shoot.life, y = shoot.y + shoot.vy * shoot.life;
      const g = ctx.createLinearGradient(x, y, x - shoot.vx * 0.22, y - shoot.vy * 0.22);
      g.addColorStop(0, 'rgba(240,239,230,.85)');
      g.addColorStop(1, 'rgba(161,158,194,0)');
      ctx.globalAlpha = Math.sin(clamp(p, 0, 1) * Math.PI);
      ctx.strokeStyle = g;
      ctx.lineWidth = 1.4;
      ctx.beginPath(); ctx.moveTo(x, y); ctx.lineTo(x - shoot.vx * 0.22, y - shoot.vy * 0.22); ctx.stroke();
      if (p >= 1) { shoot = null; nextShoot = t + 7 + SR() * 9; }
    }
    ctx.globalAlpha = 1;
  }
  addEventListener('pointermove', (e) => { mx = e.clientX / innerWidth - 0.5; my = e.clientY / innerHeight - 0.5; }, { passive: true });

  /* ---------------- boot + loop ---------------- */
  renderPrefs();
  setDelay(30);
  layoutTl();
  sizeStars();
  sizeMon();
  drawMon(0);
  mqLayout();
  measure();
  onScroll(scrollY);
  renderExport(false);
  lanesCycle(true);
  drawStars(0, 0);

  let resizeT = 0;
  addEventListener('resize', () => {
    clearTimeout(resizeT);
    resizeT = setTimeout(() => {
      layoutTl();
      sizeMon();
      drawMon(0);
      $$('.seg').forEach(placePill);
      sizeStars();
      mqLayout();
      measure();
      if (reduce) drawStars(0, 0);
    }, 120);
  });
  if (document.fonts && document.fonts.ready) document.fonts.ready.then(() => { $$('.seg').forEach(placePill); layoutTl(); mqLayout(); measure(); });
  if ('ResizeObserver' in window) new ResizeObserver(() => measure()).observe(document.body);
  setInterval(() => { if (!document.hidden && vis.exp && !paused) renderExport(false); }, 1000);

  let last = performance.now(), T = 0, rafId = 0;
  function frame(ts) {
    rafId = 0;
    if (document.hidden) return;
    const dt = Math.min(0.05, (ts - last) / 1000);
    last = ts;
    T += dt;
    if (tween) {
      tween.t = Math.min(1, tween.t + dt / tween.dur);
      const p = tween.t, e = p < 0.5 ? 8 * p ** 4 : 1 - (-2 * p + 2) ** 4 / 2;
      scrollTo(0, tween.from + (tween.to - tween.from) * e);
      if (p >= 1) tween = null;
    }
    const y = scrollY;
    const v = lastY < 0 ? 0 : (y - lastY) / Math.max(dt, 1 / 240);
    vel += (clamp(v, -5000, 5000) - vel) * Math.min(1, dt * 6);
    if (y !== lastY) { onScroll(y); lastY = y; }
    if (!reduce) {
      const starActive = !!shoot || Math.abs(vel) > 2 || Math.abs(mx - smx) + Math.abs(my - smy) > 0.002;
      starAcc += dt;
      if (starActive || starAcc >= 1 / 30) { drawStars(T, starAcc); starAcc = 0; }
      if (vis.mq) mqStep(dt);
    }
    if (vis.hero && !paused) { now += dt; updateDemo(dt); if (!reduce) drawMon(dt); }
    if (vis.seam) updateSeam(T);
    rafId = requestAnimationFrame(frame);
  }
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden && !rafId) { last = performance.now(); rafId = requestAnimationFrame(frame); }
  });
  updateDemo(0);
  rafId = requestAnimationFrame(frame);
})();
