// The slideshow: moves through the trip without reloading. Without this script
// the same controls are ordinary links.
(() => {
  const story = document.querySelector('.story');
  if (!story) return;
  const slides = JSON.parse(document.getElementById('slides').textContent);
  const $ = (sel) => story.querySelector(sel);
  const all = (sel) => [...story.querySelectorAll(sel)];
  const album = story.dataset.album;
  const mode = story.dataset.mode;
  const scope = story.dataset.scope;
  const deck = albumDeck(slides, album + '/moments/', mode);
  const days = all('.day');
  const frame = $('.frame');
  const img = $('.photo');
  const strip = $('.strip');
  const track = $('.strip-track');
  const moments = $('.moments');
  const playButton = $('.play');
  const speedButton = $('.speed');
  const detailsButton = $('.details-toggle');
  const favForm = $('form.fav');
  const favButton = $('.fav-button');
  const details = $('.details');
  const links = Object.fromEntries(all('[data-go]').map((a) => [a.dataset.go, a]));

  let i = Number(story.dataset.start);
  let j = Number(story.dataset.photo) || 0;
  let turn = 0; // drops a photo that arrives after the show has moved on
  let playing = false;
  let timer = 0;
  let daysShown = slides[i].day;

  const remembered = (key) => { try { return localStorage.getItem(key); } catch { return null; } };
  const remember = (key, v) => { try { localStorage.setItem(key, v); } catch { /* not kept */ } };
  const speeds = [3, 5, 8];
  const asked = [Number(story.dataset.speed), Number(remembered('album.seconds'))].find((n) => speeds.includes(n));
  let seconds = asked ?? 5;
  let speedNamed = Number(story.dataset.speed) > 0;

  const small = (p) => p.Thumb || p.URL;
  const place = (at, photo) => {
    const s = slides[at.i];
    const q = new URLSearchParams({ day: days[s.day].dataset.date, m: s.id });
    if (photo) q.set('p', photo.ID);
    return q;
  };
  // The address of a position, with how the show is playing.
  const query = (at, photo, how = mode) => {
    const q = place(at, photo);
    if (how !== 'complete') q.set('mode', how);
    if (scope !== 'trip') q.set('scope', scope);
    if (speedNamed) q.set('speed', seconds);
    return '?' + q;
  };
  const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;
  const countLabel = (s) => (s.picked < s.all ? `${s.picked} of ${plural(s.all, 'photo')}` : plural(s.all, 'photo'));

  // ---- the filmstrip: only the thumbnails in view are in the page ----

  const thumbs = new Map(); // photo index -> element
  let stripOf = -1;

  // Distance from one thumbnail to the next, from the stylesheet.
  const pitch = () => parseFloat(getComputedStyle(strip).getPropertyValue('--pitch')) || 64;

  function thumb(k) {
    const a = document.createElement('a');
    a.className = 'thumb';
    a.setAttribute('aria-label', `Photo ${k + 1}`);
    a.style.setProperty('--k', k);
    a.dataset.k = k;
    const pic = document.createElement('img');
    pic.alt = '';
    pic.draggable = false;
    a.append(pic);
    return a;
  }

  function drawStrip() {
    const total = slides[i].count;
    if (stripOf !== i) {
      track.textContent = '';
      thumbs.clear();
      stripOf = i;
      strip.scrollLeft = 0;
    }
    track.style.setProperty('--n', total);
    const wide = pitch();
    const first = Math.max(0, Math.floor(strip.scrollLeft / wide) - 4);
    const last = Math.min(total - 1, Math.ceil((strip.scrollLeft + strip.clientWidth) / wide) + 4);
    const wanted = new Set();
    for (let k = first; k <= last; k++) wanted.add(k);
    if (total) wanted.add(j); // the selected one takes Tab
    const focused = Number(document.activeElement?.closest('.thumb')?.dataset.k ?? -1);
    if (focused >= 0 && focused < total) wanted.add(focused);

    for (const [k, el] of thumbs) {
      if (!wanted.has(k)) {
        el.remove();
        thumbs.delete(k);
      }
    }
    for (const k of [...wanted].sort((a, b) => a - b)) {
      let el = thumbs.get(k);
      if (!el) {
        el = thumb(k);
        thumbs.set(k, el);
        // Kept in order, so that Tab and readers meet them in turn.
        const after = [...track.children].find((c) => Number(c.dataset.k) > k);
        track.insertBefore(el, after ?? null);
      }
      el.tabIndex = k === j ? 0 : -1;
      if (k === j) el.setAttribute('aria-current', 'true');
      else el.removeAttribute('aria-current');
      const p = deck.peek(i, k);
      if (p) {
        const pic = el.firstChild;
        if (pic.getAttribute('src') !== small(p)) pic.src = small(p);
        el.href = query({ i }, p);
      } else {
        const at = i;
        el.href = query({ i });
        deck.load(at, k).then(() => { if (at === i && deck.peek(at, k)) drawStrip(); });
      }
    }
  }

  function keepInStrip(k) {
    const wide = pitch();
    const left = k * wide;
    if (left < strip.scrollLeft + wide || left + 2 * wide > strip.scrollLeft + strip.clientWidth) {
      strip.scrollLeft = left - (strip.clientWidth - wide) / 2;
    }
  }

  let drawing = 0;
  strip.addEventListener('scroll', () => {
    cancelAnimationFrame(drawing);
    drawing = requestAnimationFrame(drawStrip);
  }, { passive: true });

  // ---- days and moments ----

  function card(s) {
    const a = document.createElement('a');
    a.className = 'moment';
    a.href = query({ i: s.index });
    a.dataset.index = s.index;
    const pic = document.createElement(s.hasImage ? 'img' : 'span');
    if (s.hasImage) {
      pic.src = small(s.image);
      pic.alt = '';
      pic.loading = 'lazy';
    } else {
      pic.className = 'moment-blank';
    }
    const meta = document.createElement('span');
    meta.className = 'moment-meta';
    meta.textContent = [s.time, countLabel(s)].filter(Boolean).join(' · ');
    const title = document.createElement('span');
    title.className = 'moment-title';
    title.textContent = s.short;
    a.append(pic, meta, title);
    return a;
  }

  // Keeps an item in view inside its own scroller, without moving the page.
  function reveal(box, el) {
    if (!el) return;
    const a = el.getBoundingClientRect();
    const b = box.getBoundingClientRect();
    if (a.left < b.left || a.right > b.right) box.scrollLeft += a.left + a.width / 2 - (b.left + b.width / 2);
    if (a.top < b.top || a.bottom > b.bottom) box.scrollTop += a.top + a.height / 2 - (b.top + b.height / 2);
  }

  function markNav() {
    const s = slides[i];
    if (daysShown !== s.day) {
      daysShown = s.day;
      const focused = moments.contains(document.activeElement);
      moments.replaceChildren(...slides.filter((x) => x.day === s.day).map(card));
      if (focused) moments.querySelector(`[data-index="${i}"]`)?.focus();
    }
    const mark = (el, on) => {
      if (on) el.setAttribute('aria-current', 'true');
      else el.removeAttribute('aria-current');
    };
    days.forEach((d, k) => mark(d, k === s.day));
    for (const m of moments.children) mark(m, Number(m.dataset.index) === i);
    reveal($('.story-days'), days[s.day]);
    reveal(moments, moments.querySelector('[aria-current]'));
  }

  // The words belong to the moment, so change only with it.
  function words() {
    const s = slides[i];
    $('.story-daycount').textContent = s.dayLabel;
    $('.over-when').textContent = s.when;
    $('.over h1').textContent = s.title;
    $('.over-place span').textContent = s.place;
    $('.over-place').hidden = !s.place;
    for (const name of ['caption', 'verdict', 'tip']) {
      const el = $('.details-' + name);
      el.textContent = s[name];
      el.hidden = !s[name];
    }
    const any = Boolean(s.caption || s.verdict || s.tip);
    detailsButton.hidden = !any;
    details.hidden = !any;
    details.scrollTop = 0;
    markNav();
  }

  // ---- the photo ----

  const ahead = new Map(); // url -> Image being fetched before it is needed

  // Fetches the next few photos and gives up on those no longer coming.
  function prefetch() {
    const here = turn;
    const next = [];
    for (let at = { i, j }; next.length < 4 && (at = deck.step(at, 1));) next.push(at);
    Promise.all(next.map((at) => deck.photo(at.i, at.j))).then((list) => {
      if (here !== turn) return;
      const wanted = new Set(list.filter(Boolean).map((p) => p.URL));
      for (const [url, pic] of ahead) {
        if (wanted.has(url)) continue;
        if (url !== img.getAttribute('src') && !pic.complete) pic.src = '';
        ahead.delete(url);
      }
      for (const url of wanted) {
        if (ahead.has(url)) continue;
        const pic = new Image();
        pic.src = url;
        ahead.set(url, pic);
      }
    });
  }

  function link(a, at) {
    if (!at) {
      a.removeAttribute('href');
      a.setAttribute('aria-disabled', 'true');
      a.tabIndex = 0; // focus is not lost at the ends
      return;
    }
    a.removeAttribute('aria-disabled');
    a.removeAttribute('tabindex');
    a.href = query(at, deck.peek(at.i, at.j));
  }

  // ---- favourites ----

  function markHeart(p) {
    favForm.hidden = !p;
    if (!p) return;
    favForm.action = `${album}/photos/${encodeURIComponent(p.ID)}/favourite`;
    favForm.elements.favourite.value = p.Favourite ? '0' : '1';
    favForm.elements.back.value = `${album}/show${query({ i, j }, p)}`;
    favButton.setAttribute('aria-pressed', String(Boolean(p.Favourite)));
  }

  let saving = Promise.resolve(); // one after another, so the last press wins
  let said = 0;

  function say(text) {
    $('#announce').textContent = text;
    // With the controls faded or gone, it is also shown.
    if (cinema() || story.classList.contains('is-idle')) {
      const note = $('.ended');
      note.textContent = text;
      note.hidden = false;
      clearTimeout(said);
      said = setTimeout(() => { note.hidden = true; }, 1800);
    }
  }

  // Marks or unmarks the photo on screen. It shows at once and is taken back if
  // it could not be saved.
  function favourite() {
    const p = deck.peek(i, j);
    if (!p || !slides[i].count) return;
    const want = !p.Favourite;
    const action = `${album}/photos/${encodeURIComponent(p.ID)}/favourite`;
    const show = (on) => {
      p.Favourite = on;
      const now = deck.peek(i, j);
      if (now === p) markHeart(p);
    };
    show(want);
    say(want ? 'Added to favourites' : 'Removed from favourites');
    saving = saving.then(() => fetch(action, {
      method: 'POST', keepalive: true, headers: { Accept: 'application/json' },
      body: new URLSearchParams({ favourite: want ? '1' : '0' }),
    })).then((r) => {
      if (!r.ok) throw new Error(r.status);
    }).catch(() => {
      show(!want);
      say('Favourite not saved. Try again.');
    });
  }

  function showPhoto() {
    const here = ++turn;
    const s = slides[i];
    const at = { i, j };
    const counter = $('.count');
    counter.hidden = !s.count;
    counter.textContent = `${j + 1} / ${plural(s.count, 'photo')}`;
    img.hidden = !s.count;
    $('.nophoto').hidden = Boolean(s.count);
    if (!s.count) {
      img.removeAttribute('src');
      img.alt = '';
      markHeart(null);
    }
    const address = (p) => {
      const q = query(at, p);
      history.replaceState(null, '', q);
      $('.story-close').href = `${album}?${place(at, p)}`;
      const setup = place(at, p);
      setup.set('mode', mode);
      setup.set('scope', scope);
      if (speedNamed) setup.set('speed', seconds);
      $('.settings').href = `${album}/playback?${setup}`;
      const every = $('.all-photos');
      if (every) {
        every.hidden = s.picked >= s.all;
        every.textContent = `All ${plural(s.all, 'photo')}`;
        every.href = `${album}/show${query(at, p, 'complete')}`;
      }
      link(links.prev, deck.step(at, -1));
      link(links.next, deck.step(at, 1));
      for (const [name, by] of [['prev-moment', -1], ['next-moment', 1]]) {
        const k = deck.beside(i, by);
        link(links[name], k < 0 ? null : { i: k, j: 0 });
      }
    };
    if (!s.count) address();
    deck.photo(i, j).then((p) => {
      if (here !== turn) return;
      if (s.count && j >= s.count) { // photos were removed since the page loaded
        j = s.count - 1;
        showPhoto();
        return;
      }
      if (p) {
        markHeart(p);
        if (img.getAttribute('src') !== p.URL) {
          img.src = p.URL;
          img.alt = p.Alt;
        }
        address(p);
      }
      drawStrip();
      keepInStrip(j);
      prefetch();
      if (playing) schedule();
    });
    drawStrip();
    keepInStrip(j);
  }

  function go(at) {
    if (!at || at.i < 0 || at.i >= slides.length) return;
    clearTimeout(timer);
    $('.ended').hidden = true;
    const moved = at.i !== i;
    i = at.i;
    j = Math.min(Math.max(0, at.j), deck.count(i) - 1);
    if (moved) words();
    showPhoto();
    const s = slides[i];
    const where = s.count ? `Photo ${j + 1} of ${s.count}` : 'No photo';
    $('#announce').textContent = playing ? '' : (moved
      ? `${s.title}, ${s.when}. Moment ${i + 1} of ${slides.length}. ${where}`
      : where);
    if (moved) document.dispatchEvent(new CustomEvent('album:slide', { detail: i }));
  }

  const move = (by) => go(deck.step({ i, j }, by));
  const jump = (k) => go({ i: k, j: 0 }); // a whole moment, to its first photo
  const jumpBy = (by) => jump(deck.beside(i, by));

  // ---- playback ----

  // The photo after this one within the scope being played, or null.
  function upNext() {
    const next = deck.step({ i, j }, 1);
    if (!next || next.i === i) return next;
    if (scope === 'moment' || (scope === 'day' && slides[next.i].day !== slides[i].day)) return null;
    return next;
  }

  // Where the scope being played begins.
  function scopeStart() {
    if (scope === 'moment') return { i, j: 0 };
    const k = slides.findIndex((s) => !s.skip && (scope === 'trip' || s.day === slides[i].day));
    return { i: k < 0 ? i : k, j: 0 };
  }

  // The time runs from when the photo is on screen.
  function schedule() {
    clearTimeout(timer);
    const here = turn;
    const wait = () => {
      if (!playing || here !== turn) return;
      clearTimeout(timer);
      timer = setTimeout(() => {
        const next = upNext();
        if (next) go(next);
        else {
          pause();
          $('.ended').textContent = `End of the ${scope}`;
          $('.ended').hidden = false;
          $('#announce').textContent = `End of the ${scope}`;
        }
      }, seconds * 1000);
    };
    if (img.hidden || img.complete) wait();
    else {
      img.addEventListener('load', wait, { once: true });
      img.addEventListener('error', wait, { once: true });
    }
  }

  function showPlaying() {
    story.classList.toggle('is-playing', playing);
    playButton.setAttribute('aria-label', playing ? 'Pause' : 'Play');
  }

  function play() {
    playing = true;
    showPlaying();
    $('.ended').hidden = true;
    // From the very end, start the moment, day or trip again.
    if (!upNext()) go(scopeStart());
    else schedule();
    wake();
  }

  function pause() {
    playing = false;
    clearTimeout(timer);
    showPlaying();
    wake();
  }

  const toggle = () => (playing ? pause() : play());

  const showSpeed = () => {
    speedButton.textContent = `${seconds}s`;
    speedButton.setAttribute('aria-label', `${seconds} seconds a photo. Change`);
    speedButton.title = 'Seconds a photo';
  };

  // ---- fading, cinema and full screen ----

  let idle = 0;
  const cinema = () => story.classList.contains('is-cinema');
  // Never fades what has the focus.
  const held = () => document.activeElement?.closest('[data-chrome], .cinema-off');

  function wake() {
    clearTimeout(idle);
    story.classList.remove('is-idle');
    if (playing || cinema()) {
      idle = setTimeout(() => {
        if (!held() && !document.querySelector('dialog[open]')) story.classList.add('is-idle');
      }, 3500);
    }
  }

  const cinemaOn = $('.cinema-on');
  const cinemaOff = $('.cinema-off');
  function setCinema(on) {
    story.classList.toggle('is-cinema', on);
    cinemaOff.hidden = !on;
    if (on) frame.focus();
    else cinemaOn.focus();
    wake();
  }

  const full = $('.fullscreen');
  if (document.fullscreenEnabled) {
    full.hidden = false;
    full.addEventListener('click', () => {
      if (document.fullscreenElement) document.exitFullscreen();
      else document.documentElement.requestFullscreen().catch(() => {});
    });
    document.addEventListener('fullscreenchange', () => {
      full.setAttribute('aria-pressed', String(Boolean(document.fullscreenElement)));
    });
  }

  for (const type of ['pointermove', 'pointerdown', 'keydown', 'focusin']) {
    document.addEventListener(type, wake, { passive: true });
  }

  // ---- pointer ----

  const plain = (e) => !(e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey);

  story.addEventListener('click', (e) => {
    const el = e.target.closest('a, button');
    if (!el || e.target.closest('.map-dialog, .story-map') || !plain(e)) return;
    const moment = el.closest('.moment');
    if (el.matches('.day')) jump(Number(el.dataset.first));
    else if (moment) jump(Number(moment.dataset.index));
    else if (el.matches('.thumb')) {
      // The server's own thumbnails are counted by their label.
      go({ i, j: Number(el.dataset.k ?? el.getAttribute('aria-label').split(' ')[1] - 1) });
    } else if (el.dataset.go === 'prev') move(-1);
    else if (el.dataset.go === 'next') move(1);
    else if (el.dataset.go === 'prev-moment') jumpBy(-1);
    else if (el.dataset.go === 'next-moment') jumpBy(1);
    else if (el === playButton) toggle();
    else if (el === favButton) favourite();
    else if (el === speedButton) {
      seconds = speeds[(speeds.indexOf(seconds) + 1) % speeds.length];
      speedNamed = true;
      remember('album.seconds', seconds);
      showSpeed();
      history.replaceState(null, '', query({ i }, deck.peek(i, j)));
      if (playing) schedule();
    } else if (el === detailsButton) {
      const open = !story.classList.contains('has-details');
      story.classList.toggle('has-details', open);
      detailsButton.setAttribute('aria-expanded', String(open));
    } else if (el === cinemaOn) setCinema(true);
    else if (el === cinemaOff) setCinema(false);
    else return; // Home and Close are ordinary links.
    e.preventDefault();
    // A click or tap leaves no focus behind, so that playback can fade the
    // controls. Keyboards and remotes keep their place.
    if (e.detail > 0 && !el.matches('.cinema-on, .cinema-off')) el.blur();
  });

  // The map (map.js) asks for a moment, and for playback to stop while open.
  document.addEventListener('album:goto', (e) => jump(e.detail));
  document.addEventListener('album:pause', () => { if (playing) pause(); });

  let from = null;
  frame.addEventListener('pointerdown', (e) => {
    from = e.pointerType === 'mouse' ? null : { x: e.clientX, y: e.clientY };
  });
  frame.addEventListener('pointercancel', () => { from = null; });
  frame.addEventListener('pointerup', (e) => {
    if (!from) return;
    const dx = e.clientX - from.x;
    const dy = e.clientY - from.y;
    from = null;
    if (Math.abs(dx) > 40 && Math.abs(dx) > Math.abs(dy)) move(dx < 0 ? 1 : -1);
  });

  // ---- keyboard and TV remote ----

  const shown = (el) => el.getClientRects().length > 0 && getComputedStyle(el).visibility !== 'hidden';
  const controlsIn = (row) => [...(row.matches('[tabindex]') ? [row] : []), ...row.querySelectorAll('a, button, [tabindex]')].filter(shown);

  // Moves the focus the way an arrow points: along its own row first, then to
  // the nearest control of the rows that way.
  function steer(key) {
    const now = document.activeElement;
    const own = now.closest('[data-row]');
    const a = now.getBoundingClientRect();
    const x = (r) => r.left + r.width / 2;
    const y = (r) => r.top + r.height / 2;
    const across = key === 'ArrowLeft' || key === 'ArrowRight';
    const sign = key === 'ArrowLeft' || key === 'ArrowUp' ? -1 : 1;
    const best = (list, score) => list
      .filter((el) => el !== now)
      .map((el) => {
        const b = el.getBoundingClientRect();
        const main = sign * (across ? x(b) - x(a) : y(b) - y(a));
        const side = Math.abs(across ? y(b) - y(a) : x(b) - x(a));
        // How far off to the side the two are, nothing if they overlap.
        const gap = Math.max(0, across ? Math.max(b.top - a.bottom, a.top - b.bottom) : Math.max(b.left - a.right, a.left - b.right));
        return { el, main, side, gap };
      })
      .filter((c) => c.main > 2)
      .sort((p, q) => score(p) - score(q))[0]?.el;

    // First along its own row, without leaving the line it is on. The photo
    // fills its row, so up from it leaves for the days.
    let next = best((now === frame && key === 'ArrowUp' ? [] : controlsIn(own)).filter((el) => {
      const r = el.getBoundingClientRect();
      return across ? r.top < a.bottom && r.bottom > a.top : r.left < a.right && r.right > a.left;
    }), (c) => c.main);
    if (!next) {
      // A row is entered at its current item, if it has one. Sideways, only
      // rows level with this control count.
      const entries = all('[data-row]').filter((r) => r !== own).flatMap((r) => {
        const list = controlsIn(r);
        const current = list.find((el) => el.hasAttribute('aria-current'));
        return current ? [current] : list;
      }).filter((el) => {
        const r = el.getBoundingClientRect();
        return !across || (r.top < a.bottom && r.bottom > a.top);
      });
      next = best(entries, (c) => c.main + 3 * c.gap + c.side / 10);
    }
    if (next) {
      next.focus();
      reveal(next.parentElement, next);
    }
  }

  document.addEventListener('keydown', (e) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
    // The open map has the keyboard; its Escape only closes it.
    if (document.querySelector('dialog[open]')) return;
    const focus = document.activeElement;
    const onPhoto = !focus || focus === document.body || focus === frame;

    if (e.key === 'f' || e.key === 'F') {
      if (!e.repeat) favourite();
    } else if (e.key === 'Escape') {
      if (e.repeat) return;
      if (cinema()) setCinema(false);
      else location.href = $('.story-close').href;
    } else if (e.key === ' ' && !focus?.closest('button, a')) {
      if (!e.repeat) toggle();
    } else if (e.key === 'Enter' && focus === frame) {
      if (e.repeat) return;
      if (cinema()) setCinema(false);
      else toggle();
    } else if (e.key === 'Enter' && focus?.getAttribute('aria-disabled') === 'true') {
      return;
    } else if (e.key.startsWith('Arrow')) {
      const across = e.key === 'ArrowLeft' || e.key === 'ArrowRight';
      const by = e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 1;
      if (across && e.shiftKey) jumpBy(by);
      else if (across && (onPhoto || cinema())) move(by);
      else if (cinema()) return;
      else if (onPhoto) {
        frame.focus();
        steer(e.key);
      } else if (across && focus.matches('.thumb')) {
        // The next thumbnail may not be in the page yet.
        const k = Number(focus.dataset.k) + by;
        if (k < 0 || k >= slides[i].count) steer(e.key); // off the end
        else {
          keepInStrip(k);
          drawStrip();
          thumbs.get(k)?.focus();
        }
      } else if (!across && focus === details && (by < 0 ? details.scrollTop > 0
        : details.scrollTop + details.clientHeight < details.scrollHeight - 1)) {
        return; // it scrolls
      } else steer(e.key);
    } else return;
    e.preventDefault();
  });

  // ---- start ----

  for (const el of [playButton, speedButton, cinemaOn]) el.hidden = false;
  showSpeed();
  story.classList.add('is-live'); // the strip is now drawn by position
  track.textContent = '';
  window.addEventListener('resize', () => { drawStrip(); keepInStrip(j); });
  moments.scrollTop = 0;
  markNav();
  showPhoto();
  if (mode !== 'complete') remember('album.mode', mode);
  // Asked to play: start, once. A reload does not start it again.
  if ('playNow' in story.dataset) play();
})();
