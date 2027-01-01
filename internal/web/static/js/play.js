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
  const deck = albumDeck(slides);
  const counter = $('.count');
  let j = Number(player.dataset.photo) || 0; // photo within the moment
  let turn = 0; // drops a photo that arrives after the show has moved on

  // A link to a position; the photo's id is known once its moment has loaded.
  function link(a, at) {
    if (!at) {
      a.removeAttribute('href');
      return;
    }
    const mine = turn;
    a.href = deck.address(at.i);
    if (at.j > 0) deck.photos(at.i).then((list) => { if (mine === turn) a.href = deck.address(at.i, list[at.j], at.j); });
  }

  // The photo, its place in the moment, the links and the address.
  function showPhoto() {
    const i = current;
    const mine = ++turn;
    const s = slides[i];
    const count = () => {
      counter.hidden = deck.count(i) <= 1;
      counter.textContent = `${j + 1} of ${deck.count(i)}`;
    };
    count();
    photo.hidden = !s.hasImage;
    if (!s.hasImage) {
      photo.removeAttribute('src');
      photo.alt = '';
    }
    // A zone that loses its link would drop keyboard focus.
    const focused = document.activeElement;
    link(prev, deck.step({ i, j }, -1));
    link(next, deck.step({ i, j }, 1));
    if ((focused === prev || focused === next) && !focused.href) (focused === prev ? next : prev).focus();
    deck.photos(i).then((list) => {
      if (mine !== turn) return;
      j = Math.min(j, Math.max(0, list.length - 1));
      count();
      const p = list[j];
      if (p && photo.getAttribute('src') !== p.URL) {
        photo.classList.remove('is-whole');
        photo.src = p.URL;
        photo.alt = p.Alt;
        photo.style.objectPosition = p.Position;
      }
      history.replaceState(null, '', deck.address(i, p, j));
      const after = deck.step({ i, j }, 1);
      deck.preload(after);
      deck.preload(after && deck.step(after, 1));
    });
  }

  // Keeps the current stop in view when the timeline is long enough to scroll.
  function reveal() {
    const stop = stops[current];
    track.scrollLeft = stop.offsetLeft + stop.offsetWidth / 2 - track.clientWidth / 2;
  }

  function go(at) {
    if (!at || at.i < 0 || at.i >= slides.length || (at.i === current && at.j === j)) return;
    const moved = at.i !== current;
    current = at.i;
    j = at.j;
    const i = current;
    const s = slides[i];
    const where = deck.count(i) > 1 ? ` Photo ${j + 1} of ${deck.count(i)}.` : '';
    if (moved) {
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
    }
    showPhoto();
    $('#status').textContent = moved ? `${s.when}. ${s.title}. Moment ${i + 1} of ${slides.length}.${where}` : where.trim();
    if (moved) {
      reveal();
      document.dispatchEvent(new CustomEvent('album:slide', { detail: i }));
    }
  }

  const move = (by) => go(deck.step({ i: current, j }, by));
  // A whole moment at a time, to its first photo.
  const jump = (k) => go({ i: k, j: 0 });

  // The map (map.js) asks for a moment.
  document.addEventListener('album:goto', (e) => jump(e.detail));

  function onClick(el, target) {
    el.addEventListener('click', (e) => {
      if (e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      target();
    });
  }
  onClick(prev, () => move(-1));
  onClick(next, () => move(1));
  stops.forEach((stop, k) => onClick(stop, () => jump(k)));

  document.addEventListener('keydown', (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    // The open map has the keyboard; its Escape only closes it.
    if (document.querySelector('dialog[open]')) return;
    // With Shift, on to the next moment.
    if (e.key === 'ArrowLeft') e.shiftKey ? jump(current - 1) : move(-1);
    else if (e.key === 'ArrowRight') e.shiftKey ? jump(current + 1) : move(1);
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
    if (Math.abs(dx) > 40 && Math.abs(dx) > Math.abs(dy)) move(dx < 0 ? 1 : -1);
  });

  reveal();
  deck.fitPhoto(photo, 0.7, 2);
  showPhoto();
}
