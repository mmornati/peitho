// Peitho explainer player. The voice over is the clock: every scene and
// animation is a pure function of the current time, so seeking just works.
(async () => {
  const $ = (s, r = document) => r.querySelector(s);
  const $$ = (s, r = document) => [...r.querySelectorAll(s)];
  const params = new URLSearchParams(location.search);
  if (params.has('embed')) {
    document.body.classList.remove('page');
    document.body.classList.add('embed');
    $$('body > header, body > footer').forEach((e) => e.remove());
  }

  const player = $('[data-player]');
  const stage = $('[data-stage]');
  const audio = $('[data-audio]');
  const [cues, script] = await Promise.all([
    fetch('cues.json').then((r) => r.json()),
    fetch('script.json').then((r) => r.json()),
  ]);
  // Load the voice in memory so that seeking works on any static host.
  const voiceReady = fetch('voice.mp3')
    .then((r) => (r.ok ? r.blob() : Promise.reject(new Error(String(r.status)))))
    .then((b) => {
      audio.src = URL.createObjectURL(b);
      audio.addEventListener('loadedmetadata', () => (audio.currentTime = base), { once: true });
    })
    .catch(() => {
      audio.src = 'voice.mp3'; // stream it instead
    });
  let base = 0; // the timer clock, and where the audio starts
  const duration = cues.duration;
  const scenes = cues.scenes.map((c, i) => {
    const s = script.scenes.find((x) => x.id === c.id);
    const next = cues.scenes[i + 1];
    return {
      ...c,
      el: $(`[data-scene="${c.id}"]`, stage),
      until: next ? next.start : duration, // a scene stays up until the next one starts
      chapter: s.chapter,
      caption: s.caption ?? s.say,
    };
  });
  // Chapters inherit forward
  let chapter = '';
  for (const s of scenes) s.chapter = chapter = s.chapter ?? chapter;

  // Captions: sentences, timed in proportion to their length
  const lines = [];
  for (const s of scenes) {
    const parts = s.caption.match(/[^.!?:]+[.!?:]+["”]?\s*|[^.!?:]+$/g) ?? [s.caption];
    const total = parts.reduce((n, p) => n + p.length, 0);
    let t = s.start;
    for (const p of parts) {
      const d = ((s.end - s.start) * p.length) / total;
      lines.push({ start: t, end: t + d + 0.25, text: p.trim() });
      t += d;
    }
  }

  // Scale the 1920x1080 stage to the player
  const fit = () => {
    const r = player.getBoundingClientRect();
    const k = Math.min(r.width / 1920, r.height / 1080);
    // origin 0 0: scale, then move back by half the stage, centered on the player
    stage.style.transform = `scale(${k}) translate(-50%, -50%)`;
  };
  new ResizeObserver(fit).observe(player);
  fit();

  // Animated elements, with times relative to their scene
  for (const s of scenes) {
    s.items = $$('[data-at]', s.el).map((el) => ({
      el,
      at: parseFloat(el.dataset.at),
      out: el.dataset.out ? parseFloat(el.dataset.out) : Infinity,
      x: el.dataset.x ? parseFloat(el.dataset.x) : Infinity,
      typed: el.dataset.typed,
      speed: parseFloat(el.dataset.speed || '12'),
      kb: el.dataset.kb ? el.dataset.kb.split(',').map(Number) : null,
      wipe: el.dataset.wipe ? el.dataset.wipe.split(',').map(Number) : null,
      path: el.dataset.path
        ? el.dataset.path.split(';').map((p) => {
            const [t, xy] = p.split(':');
            const [x, y] = xy.split(',').map(Number);
            return { t: +t, x, y };
          })
        : null,
    }));
  }

  const ease = (f) => (f < 0.5 ? 2 * f * f : 1 - (-2 * f + 2) ** 2 / 2);
  const clamp = (v, a = 0, b = 1) => Math.max(a, Math.min(b, v));
  const cc = $('[data-cc]');
  let lastCaption = '';

  const render = (t) => {
    for (const s of scenes) {
      const on = t >= s.start - 0.35 && t < s.until - 0.05;
      s.el.classList.toggle('on', on);
      if (!on && !(t >= s.until - 0.6 && t < s.until + 0.6)) continue;
      const lt = t - s.start;
      for (const it of s.items) {
        it.el.classList.toggle('in', lt >= it.at && lt < it.out);
        it.el.classList.toggle('out', lt >= it.out);
        if (it.x !== Infinity) it.el.classList.toggle('x', lt >= it.x);
        if (it.typed) it.el.textContent = it.typed.slice(0, clamp(Math.floor((lt - it.at) * it.speed), 0, it.typed.length));
        if (it.kb) {
          const [a, b, s0, s1] = it.kb;
          it.el.style.transform = `scale(${s0 + (s1 - s0) * ease(clamp((lt - a) / (b - a)))})`;
        }
        if (it.wipe) {
          const [a, d] = it.wipe;
          it.el.style.setProperty('--w', `${100 - 100 * ease(clamp((lt - a) / d))}%`);
        }
        if (it.path) {
          let p = it.path[0];
          for (let i = 1; i < it.path.length; i++) {
            const q = it.path[i];
            if (lt >= q.t) p = q;
          }
          it.el.style.left = `${p.x}px`;
          it.el.style.top = `${p.y}px`;
        }
      }
    }
    const line = lines.find((l) => t >= l.start && t < l.end);
    const text = line ? line.text : '';
    if (text !== lastCaption) {
      lastCaption = text;
      cc.replaceChildren(...(text ? [Object.assign(document.createElement('span'), { textContent: text })] : []));
    }
    const cur = [...scenes].reverse().find((s) => t >= s.start - 0.35) ?? scenes[0];
    chapterEl.textContent = cur.chapter;
    const f = clamp(t / duration);
    fill.style.width = `${f * 100}%`;
    knob.style.left = `${f * 100}%`;
    seek.setAttribute('aria-valuenow', String(Math.round(f * 100)));
    timeEl.textContent = `${fmt(t)} / ${fmt(duration)}`;
  };

  // Clock: the audio when it can play, a timer otherwise (muted, blocked, missing)
  let playing = false;
  let useAudio = true;
  let startedAt = 0;
  const now = () => (useAudio ? audio.currentTime : playing ? base + (performance.now() - startedAt) / 1000 : base);
  const setTime = (t) => {
    t = clamp(t, 0, duration);
    base = t;
    startedAt = performance.now();
    try {
      audio.currentTime = t;
    } catch {
      /* not seekable yet */
    }
    render(t);
  };
  const fmt = (s) => `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, '0')}`;

  const playBtn = $('[data-play]');
  const play = async () => {
    $('[data-poster]').hidden = true;
    player.classList.remove('paused', 'ended');
    if (now() >= duration - 0.1) setTime(0);
    playing = true;
    base = now();
    startedAt = performance.now();
    if (useAudio) {
      await Promise.race([voiceReady, new Promise((r) => setTimeout(r, 4000))]);
      if (audio.readyState < 1) await new Promise((r) => { audio.addEventListener('loadedmetadata', r, { once: true }); setTimeout(r, 3000); });
      if (Math.abs(audio.currentTime - base) > 0.5) audio.currentTime = base;
      try {
        await audio.play();
      } catch {
        useAudio = false; // keep going silently, captions carry the words
        toast('Sound blocked: playing with captions');
      }
    }
    $('[data-icon-play]', playBtn).hidden = true;
    $('[data-icon-pause]', playBtn).hidden = false;
    playBtn.setAttribute('aria-label', 'Pause');
    loop();
  };
  const pause = () => {
    base = now();
    playing = false;
    audio.pause();
    player.classList.add('paused');
    $('[data-icon-play]', playBtn).hidden = false;
    $('[data-icon-pause]', playBtn).hidden = true;
    playBtn.setAttribute('aria-label', 'Play');
  };
  let raf = 0;
  const loop = () => {
    cancelAnimationFrame(raf);
    const step = () => {
      const t = now();
      render(t);
      if (t >= duration) {
        pause();
        player.classList.add('ended');
        return;
      }
      if (playing) raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
  };
  audio.addEventListener('error', () => {
    if (useAudio) {
      base = audio.currentTime || base;
      startedAt = performance.now();
      useAudio = false;
    }
  });

  // Controls
  const seek = $('[data-seek]');
  const fill = $('[data-fill]');
  const knob = $('[data-knob]');
  const chap = $('[data-chap]');
  const timeEl = $('[data-time]');
  const chapterEl = $('[data-chapter]');
  for (const s of scenes) {
    if (!script.scenes.find((x) => x.id === s.id).chapter) continue;
    const tick = document.createElement('div');
    tick.className = 'tick';
    tick.style.left = `${(s.start / duration) * 100}%`;
    seek.appendChild(tick);
  }
  const at = (e) => {
    const r = seek.getBoundingClientRect();
    return clamp((e.clientX - r.left) / r.width) * duration;
  };
  let dragging = false;
  seek.addEventListener('pointerdown', (e) => {
    dragging = true;
    seek.setPointerCapture(e.pointerId);
    setTime(at(e));
  });
  seek.addEventListener('pointermove', (e) => {
    const t = at(e);
    const s = [...scenes].reverse().find((x) => t >= x.start - 0.35) ?? scenes[0];
    chap.textContent = `${fmt(t)} · ${s.chapter}`;
    chap.style.left = `${(t / duration) * 100}%`;
    if (dragging) setTime(t);
  });
  seek.addEventListener('pointerup', () => (dragging = false));
  seek.addEventListener('keydown', (e) => {
    const d = { ArrowLeft: -5, ArrowRight: 5 }[e.key];
    if (d) {
      e.preventDefault();
      e.stopPropagation();
      setTime(now() + d);
    }
  });
  playBtn.addEventListener('click', () => (playing ? pause() : play()));
  $('[data-poster]').addEventListener('click', play);
  $('[data-replay]').addEventListener('click', () => {
    setTime(0);
    play();
  });
  const ccBtn = $('[data-cc-toggle]');
  const toggleCC = () => {
    const off = player.classList.toggle('nocc');
    ccBtn.setAttribute('aria-pressed', String(!off));
  };
  ccBtn.addEventListener('click', toggleCC);
  const muteBtn = $('[data-mute]');
  const toggleMute = () => {
    audio.muted = !audio.muted;
    muteBtn.setAttribute('aria-pressed', String(!audio.muted));
  };
  muteBtn.addEventListener('click', toggleMute);
  const fs = () => (document.fullscreenElement ? document.exitFullscreen() : player.requestFullscreen?.());
  $('[data-fs]').addEventListener('click', fs);

  // Show controls while the pointer moves
  let hide = 0;
  player.addEventListener('pointermove', () => {
    player.classList.add('chrome');
    clearTimeout(hide);
    hide = setTimeout(() => player.classList.remove('chrome'), 2200);
  });
  document.addEventListener('keydown', (e) => {
    if (e.target.closest?.('input, textarea')) return;
    if (e.target.closest?.('button') && (e.key === ' ' || e.key === 'Enter')) return;
    const k = e.key.toLowerCase();
    if (k === ' ' || k === 'k') (playing ? pause() : play(), e.preventDefault());
    else if (k === 'arrowleft') setTime(now() - 5);
    else if (k === 'arrowright') setTime(now() + 5);
    else if (k === 'c') toggleCC();
    else if (k === 'm') toggleMute();
    else if (k === 'f') fs();
  });

  const toastEl = $('[data-toast]');
  const toast = (msg) => {
    toastEl.textContent = msg;
    toastEl.classList.add('on');
    setTimeout(() => toastEl.classList.remove('on'), 2200);
  };
  $('[data-share]')?.addEventListener('click', async () => {
    const u = new URL(location.href);
    u.search = '';
    const t = Math.floor(now());
    if (t > 2) u.searchParams.set('t', String(t));
    try {
      await navigator.clipboard.writeText(u.toString());
      toast(t > 2 ? `Link copied, starting at ${fmt(t)}` : 'Link copied');
    } catch {
      toast(u.toString());
    }
  });

  // Start at ?t= when given; show the first frame behind the poster otherwise
  const t0 = parseFloat(params.get('t') || '0');
  setTime(t0 > 0 ? t0 : scenes[0].start + 1.6);
  if (t0 > 0) {
    $('[data-poster] small').textContent = `Starts at ${fmt(t0)} · voice over in English · captions on`;
  } else {
    base = 0;
    try {
      audio.currentTime = 0;
    } catch {
      /* not loaded yet: it starts at 0 anyway */
    }
  }
  // Test hook: render any time without playing (used to check frames)
  window.peithoVideo = { render: (t) => setTime(t), duration, scenes: scenes.map(({ id, start, end }) => ({ id, start, end })) };
})();
