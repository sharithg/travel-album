// Moves between slides without reloading. Without this script the same controls
// are ordinary links.
const player = document.querySelector('.player[data-start]');
if (player) {
  const slides = JSON.parse(document.getElementById('slides').textContent);
  const $ = (sel) => player.querySelector(sel);
  const photo = $('#photo');
  const prev = $('.prev');
  const next = $('.next');
  const track = $('.track');
  const words = $('.words');
  const stops = [...player.querySelectorAll('.stop')];
  let current = Number(player.dataset.start);

  const url = (slide) => '?m=' + encodeURIComponent(slide.id);

  function link(a, slide) {
    if (slide) a.href = url(slide);
    else a.removeAttribute('href');
  }

  function preload() {
    const slide = slides[current + 1];
    if (slide && slide.hasImage) new Image().src = slide.image.URL;
  }

  // Keeps the current stop in view when the timeline is long enough to scroll.
  function reveal() {
    const stop = stops[current];
    track.scrollLeft = stop.offsetLeft + stop.offsetWidth / 2 - track.clientWidth / 2;
  }

  function go(i) {
    if (i < 0 || i >= slides.length || i === current) return;
    current = i;
    const s = slides[i];
    photo.hidden = !s.hasImage;
    if (s.hasImage) {
      photo.src = s.image.URL;
      photo.alt = s.image.Alt;
      photo.style.objectPosition = s.image.Position;
    } else {
      photo.removeAttribute('src');
      photo.alt = '';
    }
    $('.when').textContent = s.when;
    $('.words h1').textContent = s.title;
    $('.caption').textContent = s.caption;
    $('.place span').textContent = s.phonePlace;
    $('.place').hidden = !s.phonePlace;
    words.scrollTop = 0;
    stops.forEach((stop, k) => {
      stop.classList.toggle('past', k < i);
      if (k === i) stop.setAttribute('aria-current', 'true');
      else stop.removeAttribute('aria-current');
    });
    // A zone that loses its link would drop keyboard focus.
    const focused = document.activeElement;
    link(prev, slides[i - 1]);
    link(next, slides[i + 1]);
    if ((focused === prev || focused === next) && !focused.href) (focused === prev ? next : prev).focus();
    $('#status').textContent = `${s.when}. ${s.title}. Moment ${i + 1} of ${slides.length}.`;
    history.replaceState(null, '', url(s));
    reveal();
    preload();
    document.dispatchEvent(new CustomEvent('album:slide', { detail: i }));
  }

  // The map (map.js) asks for a moment.
  document.addEventListener('album:goto', (e) => go(e.detail));

  function onClick(el, target) {
    el.addEventListener('click', (e) => {
      if (e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      go(target());
    });
  }
  onClick(prev, () => current - 1);
  onClick(next, () => current + 1);
  stops.forEach((stop, k) => onClick(stop, () => k));

  document.addEventListener('keydown', (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    // The open map has the keyboard; its Escape only closes it.
    if (document.querySelector('dialog[open]')) return;
    if (e.key === 'ArrowLeft') go(current - 1);
    else if (e.key === 'ArrowRight') go(current + 1);
    else if (e.key === 'Escape' && !e.repeat) location.href = $('.close').href;
    else return;
    e.preventDefault();
  });

  const media = $('.media');
  let from = null;
  media.addEventListener('pointerdown', (e) => {
    from = e.pointerType === 'mouse' ? null : { x: e.clientX, y: e.clientY };
  });
  media.addEventListener('pointercancel', () => { from = null; });
  media.addEventListener('pointerup', (e) => {
    if (!from) return;
    const dx = e.clientX - from.x;
    const dy = e.clientY - from.y;
    from = null;
    if (Math.abs(dx) > 40 && Math.abs(dx) > Math.abs(dy)) go(current + (dx < 0 ? 1 : -1));
  });

  reveal();
  preload();
}
