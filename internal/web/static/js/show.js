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
  let timer = 0;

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

  // album.Image has no JSON tags, so its keys are capitalised; accept both.
  const url = (s) => s.image.URL ?? s.image.url;
  const alt = (s) => s.image.Alt ?? s.image.alt;

  const preload = () => {
    const next = slides[(i + 1) % slides.length];
    if (next.hasImage) new Image().src = url(next);
  };

  const render = () => {
    const s = slides[i];
    for (const name of ['tvWhen', 'title', 'caption', 'verdict', 'tip', 'place', 'city']) field(name, s[name]);
    $('.show-rec').hidden = !(s.verdict || s.tip);

    photo.hidden = !s.hasImage;
    $('.show-nophoto').hidden = s.hasImage;
    if (s.hasImage) {
      photo.src = url(s);
      photo.alt = alt(s);
    } else {
      photo.removeAttribute('src');
      photo.alt = '';
    }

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
    preload();
    document.dispatchEvent(new CustomEvent('album:slide', { detail: i }));
  };

  const go = (k) => {
    i = (k + slides.length) % slides.length;
    render();
    const here = new URL(location.href);
    here.searchParams.set('m', slides[i].id);
    history.replaceState(null, '', here);
    $('#announce').textContent = timer ? '' :
      [slides[i].title, slides[i].tvWhen, `${i + 1} of ${slides.length}`].join(', ');
  };

  const schedule = () => {
    clearInterval(timer);
    timer = setInterval(() => go(i + 1), 5000);
  };
  // A manual move while playing gives the new slide its full five seconds.
  const move = (k) => {
    if (timer) schedule();
    go(k);
  };
  const toggle = () => {
    if (timer) {
      clearInterval(timer);
      timer = 0;
    } else {
      schedule();
    }
    play.textContent = timer ? 'Pause' : 'Play';
  };

  // The map (map.js) asks for a moment, and for autoplay to stop while open.
  document.addEventListener('album:goto', (e) => move(e.detail));
  document.addEventListener('album:pause', () => { if (timer) toggle(); });

  $('.show-controls').hidden = false;
  play.addEventListener('click', toggle);
  for (const b of document.querySelectorAll('[data-step]')) {
    b.addEventListener('click', () => move(i + Number(b.dataset.step)));
  }
  stops.forEach((stop, k) => stop.addEventListener('click', (e) => {
    if (e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    move(k);
  }));

  document.addEventListener('keydown', (e) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
    // The open map has the keyboard; its Escape only closes it.
    if (document.querySelector('dialog[open]')) return;
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      move(i + (e.key === 'ArrowLeft' ? -1 : 1));
    } else if (e.key === ' ' && !e.target.closest('button')) {
      // A focused button handles Space itself.
      e.preventDefault();
      if (!e.repeat) toggle();
    } else if (e.key === 'Escape' && !e.repeat) {
      location.href = $('.show-close').href;
    }
  });

  window.addEventListener('resize', () => { fit(); reveal(); });
  document.fonts.ready.then(() => { fit(); reveal(); });
  fit();
  reveal();
  preload();
})();
