// TV slideshow: moves between the server's slides without reloading.
(() => {
  const data = document.getElementById('slides');
  if (!data) return;
  const slides = JSON.parse(data.textContent);
  const $ = (s) => document.querySelector(s);
  const stops = [...document.querySelectorAll('.stop')];
  const days = [...document.querySelectorAll('.show-day')];
  const text = $('.show-text');
  const photo = $('.show-photo');
  const map = $('.show-map');
  const play = $('.show-play');
  const timeline = $('.show-timeline');
  let i = Math.max(0, stops.findIndex((s) => s.classList.contains('is-current')));
  const deck = albumDeck(slides);
  const counter = $('.show-count');
  let j = Number($('.show-controls').dataset.photo) || 0; // photo within the moment
  let playing = false;
  let timer = 0;
  let turn = 0; // drops a photo that arrives after the show has moved on

  const field = (name, value) => {
    const el = $(name === 'title' ? '.show-text h1' : `[data-f="${name}"]`);
    el.textContent = value;
    // The date, title, place and city lines stay in the layout when empty.
    if (name === 'caption' || name === 'verdict' || name === 'tip') el.hidden = !value;
  };

  // Shrink long text until it fits beside the map.
  const fit = () => {
    let scale = 1;
    text.style.removeProperty('--fit');
    while (scale > 0.65 && text.scrollHeight > text.clientHeight + 1) {
      scale -= 0.05;
      text.style.setProperty('--fit', scale.toFixed(2));
    }
    text.scrollTop = 0;
  };

  // Keep the current stop visible when the timeline is wider than the screen.
  const reveal = () => {
    const a = stops[i].getBoundingClientRect();
    const b = timeline.getBoundingClientRect();
    if (a.left < b.left || a.right > b.right) {
      timeline.scrollLeft += a.left + a.width / 2 - (b.left + b.width / 2);
    }
  };

  // The photo, its place in the moment and the address follow the position.
  const showPhoto = () => {
    const at = i;
    const mine = ++turn;
    const s = slides[i];
    photo.hidden = !s.hasImage;
    $('.show-nophoto').hidden = s.hasImage;
    const count = () => {
      counter.hidden = deck.count(at) <= 1;
      counter.textContent = `${j + 1} of ${deck.count(at)}`;
    };
    count();
    if (!s.hasImage) {
      photo.removeAttribute('src');
      photo.alt = '';
    }
    deck.photos(at).then((list) => {
      if (mine !== turn) return;
      j = Math.min(j, Math.max(0, list.length - 1));
      count();
      const p = list[j];
      if (p && photo.getAttribute('src') !== p.URL) {
        photo.classList.remove('is-whole');
        photo.src = p.URL;
        photo.alt = p.Alt;
      }
      history.replaceState(null, '', deck.address(at, p, j));
      const next = deck.step({ i: at, j }, 1, true);
      deck.preload(next);
      deck.preload(next && deck.step(next, 1, true));
    });
  };

  // The words, map and timeline belong to the moment, so change only with it.
  const render = () => {
    const s = slides[i];
    for (const name of ['tvWhen', 'title', 'caption', 'verdict', 'tip', 'place', 'city']) field(name, s[name]);
    $('.show-rec').hidden = !(s.verdict || s.tip);

    if (map) {
      map.toggleAttribute('hidden', !s.hasPin);
      for (const c of map.querySelectorAll('circle')) {
        c.setAttribute('cx', s.mapX);
        c.setAttribute('cy', s.mapY);
      }
    }

    stops.forEach((stop, k) => {
      stop.classList.toggle('is-past', k < i);
      stop.classList.toggle('is-current', k === i);
      stop.classList.toggle('is-future', k > i);
      if (k === i) stop.setAttribute('aria-current', 'step');
      else stop.removeAttribute('aria-current');
    });
    days.forEach((day, d) => day.classList.toggle('is-today', d === s.dayIndex));

    fit();
    reveal();
    document.dispatchEvent(new CustomEvent('album:slide', { detail: i }));
  };

  const go = (at) => {
    const moved = at.i !== i;
    ({ i, j } = at);
    if (moved) render();
    showPhoto();
    const s = slides[i];
    const where = deck.count(i) > 1 ? `photo ${j + 1} of ${deck.count(i)}` : '';
    $('#announce').textContent = playing ? '' : (moved
      ? [s.title, s.tvWhen, `${i + 1} of ${slides.length}`, where]
      : [where, s.title]).filter(Boolean).join(', ');
  };

  // The first photo stays long enough to read the words beside it.
  const schedule = () => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      go(deck.step({ i, j }, 1, true));
      schedule();
    }, j === 0 ? 5000 : 3500);
  };
  // A manual move while playing gives the new photo its full time.
  const moveTo = (at) => {
    if (!at) return;
    go(at);
    if (playing) schedule();
  };
  const move = (by) => moveTo(deck.step({ i, j }, by, true));
  // A whole moment at a time, to its first photo.
  const jump = (k) => moveTo({ i: (k + slides.length) % slides.length, j: 0 });
  // The way out fades while the show plays by itself and nobody is there.
  const exits = $('.exits');
  let idle = 0;
  const wake = () => {
    clearTimeout(idle);
    exits.classList.remove('is-idle');
    if (playing) {
      idle = setTimeout(() => {
        if (!exits.contains(document.activeElement)) exits.classList.add('is-idle');
      }, 3000);
    }
  };
  for (const type of ['pointermove', 'pointerdown', 'touchstart', 'keydown', 'focusin']) {
    document.addEventListener(type, wake, { passive: true });
  }
  const toggle = () => {
    playing = !playing;
    if (playing) schedule();
    else clearTimeout(timer);
    play.textContent = playing ? 'Pause' : 'Play';
    wake();
  };

  // The map (map.js) asks for a moment, and for autoplay to stop while open.
  document.addEventListener('album:goto', (e) => jump(e.detail));
  document.addEventListener('album:pause', () => { if (playing) toggle(); });

  $('.show-controls').hidden = false;
  play.addEventListener('click', toggle);
  for (const b of document.querySelectorAll('[data-step]')) {
    b.addEventListener('click', () => move(Number(b.dataset.step)));
  }
  stops.forEach((stop, k) => stop.addEventListener('click', (e) => {
    if (e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    jump(k);
  }));

  document.addEventListener('keydown', (e) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
    // The open map has the keyboard; its Escape only closes it.
    if (document.querySelector('dialog[open]')) return;
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      // With Shift, on to the next moment.
      const by = e.key === 'ArrowLeft' ? -1 : 1;
      if (e.shiftKey) jump(i + by);
      else move(by);
    } else if (e.key === ' ' && !e.target.closest('button')) {
      // A focused button handles Space itself.
      e.preventDefault();
      if (!e.repeat) toggle();
    } else if (e.key === 'Escape' && !e.repeat) {
      location.href = $('.exit-close').href;
    }
  });

  window.addEventListener('resize', () => { fit(); reveal(); });
  document.fonts.ready.then(() => { fit(); reveal(); });
  fit();
  reveal();
  deck.fitPhoto(photo, 1, 2.2);
  showPhoto();
})();
