// Peitho website: small, dependency-free interactions.
(() => {
  const $ = (s, r = document) => r.querySelector(s);
  const $$ = (s, r = document) => [...r.querySelectorAll(s)];
  const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;

  // Copy buttons
  $$('[data-copy]').forEach((b) =>
    b.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(b.dataset.copy);
        b.textContent = 'Copied';
        setTimeout(() => (b.textContent = 'Copy'), 1500);
      } catch {
        /* clipboard not allowed: nothing to do */
      }
    }),
  );

  // Reveal on scroll
  const io = new IntersectionObserver(
    (es) => es.forEach((e) => e.isIntersecting && (e.target.classList.add('in'), io.unobserve(e.target))),
    { threshold: 0.15 },
  );
  $$('.reveal').forEach((el, i) => {
    el.style.transitionDelay = `${(i % 4) * 80}ms`;
    io.observe(el);
  });

  // The loop: tabs that play by themselves until someone takes over
  const loop = $('[data-loop]');
  if (loop) {
    const tabs = $$('[role="tab"]', loop);
    const step = 7000;
    let current = 0;
    let started = 0;
    let auto = !reduced;
    let paused = false;
    let raf = 0;
    const show = (i) => {
      current = i;
      tabs.forEach((t, j) => {
        const on = j === i;
        t.setAttribute('aria-selected', String(on));
        t.tabIndex = on ? 0 : -1;
        const p = document.getElementById(t.getAttribute('aria-controls'));
        p.hidden = !on;
        p.classList.toggle('on', on);
        $('.progress i', t).style.width = '0';
      });
      started = performance.now();
    };
    const tick = (now) => {
      if (auto && !paused) {
        const f = Math.min(1, (now - started) / step);
        $('.progress i', tabs[current]).style.width = `${f * 100}%`;
        if (f >= 1) show((current + 1) % tabs.length);
      } else {
        started = now - (parseFloat($('.progress i', tabs[current]).style.width) / 100 || 0) * step;
      }
      raf = requestAnimationFrame(tick);
    };
    tabs.forEach((t, i) => {
      t.addEventListener('click', () => {
        auto = false;
        show(i);
      });
      t.addEventListener('keydown', (e) => {
        const d = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 }[e.key];
        if (!d) return;
        e.preventDefault();
        auto = false;
        const n = (current + d + tabs.length) % tabs.length;
        show(n);
        tabs[n].focus();
      });
    });
    loop.addEventListener('mouseenter', () => (paused = true));
    loop.addEventListener('mouseleave', () => (paused = false));
    // Only play while the section is on screen.
    new IntersectionObserver(([e]) => {
      if (e.isIntersecting && !raf) {
        started = performance.now();
        raf = requestAnimationFrame(tick);
      } else if (!e.isIntersecting && raf) {
        cancelAnimationFrame(raf);
        raf = 0;
      }
    }).observe(loop);
    show(0);
  }

  // Webhook messages, from the events of the captured run
  const hooks = $('[data-hooks]');
  if (hooks) {
    fetch('assets/shots/loop.json')
      .then((r) => r.json())
      .then(({ hooks: events }) => {
        const pick = [
          events.find((e) => e.kind === 'comment' && e.commentId === 1),
          events.find((e) => e.kind === 'comment' && e.commentId === 2),
          events.find((e) => e.kind === 'version' && e.version === 2),
          events.find((e) => e.kind === 'reply' && e.commentId === 1),
          events.find((e) => e.kind === 'reply' && e.commentId === 2),
        ].filter(Boolean);
        // Built with DOM nodes, never HTML strings: the events are data.
        const h = (tag, props = {}, ...kids) => {
          const el = Object.assign(document.createElement(tag), props);
          el.append(...kids.filter((k) => k !== null && k !== undefined));
          return el;
        };
        const url = 'https://slides.example.com/d/1';
        const deck = (e) => h('a', { href: url, rel: 'nofollow', textContent: e.deckTitle });
        const who = (e) => [h('b', { textContent: e.author || 'Marco' }), e.agent ? ' (agent)' : ''];
        const line = (e) =>
          ({
            comment: ['💬 ', ...who(e), ` commented on slide ${e.slide} of `, deck(e)],
            reply: ['↩️ ', ...who(e), ` replied to comment #${e.commentId} on slide ${e.slide} of `, deck(e)],
            version: ['🆕 ', ...who(e), ` published version ${e.version} of `, deck(e),
              ...(e.changes ? [h('br'), `${e.changes} · `, h('a', { href: `${url}/diff?from=${e.version - 1}&to=${e.version}`, rel: 'nofollow', textContent: 'see the changes' })] : [])],
          })[e.kind] ?? [];
        let minute = 2;
        hooks.replaceChildren(
          ...pick.map((e) => {
            const time = `9:${String((minute += e.kind === 'version' ? 9 : 1)).padStart(2, '0')} AM`;
            return h(
              'div', { className: 'msg' },
              h('img', { className: 'av', src: 'assets/logo.svg', alt: '' }),
              h('div', {},
                h('div', { className: 'who' }, 'Peitho', h('span', { className: 'app', textContent: 'APP' }), h('small', { textContent: time })),
                h('div', { className: 'txt' }, ...line(e), e.body ? h('blockquote', { textContent: e.body }) : null),
              ),
            );
          }),
        );
      })
      .catch(() => {
        hooks.textContent = 'Notifications could not be loaded.';
      });
  }

  // Before / after slider
  const cmp = $('[data-compare]');
  if (cmp) {
    const knob = $('button', cmp);
    const set = (x) => {
      x = Math.max(0, Math.min(100, x));
      cmp.style.setProperty('--x', `${x}%`);
      knob.setAttribute('aria-valuenow', String(Math.round(x)));
    };
    const fromEvent = (e) => {
      const r = cmp.getBoundingClientRect();
      set(((e.clientX - r.left) / r.width) * 100);
    };
    let drag = false;
    cmp.addEventListener('pointerdown', (e) => {
      drag = true;
      cmp.setPointerCapture(e.pointerId);
      fromEvent(e);
    });
    cmp.addEventListener('pointermove', (e) => drag && fromEvent(e));
    cmp.addEventListener('pointerup', () => (drag = false));
    knob.addEventListener('keydown', (e) => {
      const d = { ArrowLeft: -5, ArrowRight: 5 }[e.key];
      if (d) {
        e.preventDefault();
        set(parseFloat(knob.getAttribute('aria-valuenow')) + d);
      }
    });
    // A gentle hint the first time it is seen
    if (!reduced) {
      const hint = new IntersectionObserver(([e]) => {
        if (!e.isIntersecting) return;
        hint.disconnect();
        const t0 = performance.now();
        const anim = (now) => {
          const t = (now - t0) / 2200;
          if (t > 1 || drag) return;
          set(12 + Math.sin(t * Math.PI) * 58);
          requestAnimationFrame(anim);
        };
        requestAnimationFrame(anim);
      }, { threshold: 0.6 });
      hint.observe(cmp);
    }
  }

  // Theme tabs
  const themes = $('[data-themes]');
  if (themes) {
    const tabs = $$('[data-theme]', themes);
    tabs.forEach((t) =>
      t.addEventListener('click', () => {
        tabs.forEach((o) => o.setAttribute('aria-selected', String(o === t)));
        const name = t.dataset.theme;
        $('[data-theme-name]', themes).textContent = name;
        $$('[data-shot]', themes).forEach((img) => {
          img.src = `assets/shots/theme-${name}-${img.dataset.shot}.jpg`;
          img.alt = img.alt.replace(/in the \w+ theme/, `in the ${name} theme`);
        });
      }),
    );
  }
})();
