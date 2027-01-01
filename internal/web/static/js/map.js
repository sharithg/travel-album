// The live map of the slideshow: a small one that follows the current moment,
// and a full-screen one to explore the trip. It talks to show.js through
// events: they send album:slide, it sends album:goto and album:pause.
(() => {
  const corner = document.querySelector('.map-corner');
  const dialog = document.querySelector('.map-dialog');
  const data = document.getElementById('slides');
  if (!corner || !dialog || !data || !window.albumMap) return;
  // Private windows may refuse storage; the map then just starts open.
  const key = 'album.map';
  const remembered = () => { try { return localStorage.getItem(key); } catch { return null; } };
  const remember = (v) => { try { localStorage.setItem(key, v); } catch { /* not kept */ } };

  const slides = JSON.parse(data.textContent);
  // Stops with a position, in time order.
  const stops = slides.filter((s) => s.lat != null && s.lng != null);
  const $ = (sel) => dialog.querySelector(sel);
  const opener = corner.querySelector('.map-open');
  const card = $('.map-card');
  let current = Number(corner.dataset.start);
  let selected = -1;
  let mini = null;
  let full = null;
  let gl = null;
  let loading = false;
  const markers = new Map();

  const at = (s) => [s.lng, s.lat];
  const located = (s) => s.lat != null && s.lng != null;

  // Metres between two stops; close enough at the distances that matter here.
  const metres = (a, b) => {
    const rad = Math.PI / 180;
    const x = (b.lng - a.lng) * rad * Math.cos(((a.lat + b.lat) / 2) * rad);
    return Math.hypot(x, (b.lat - a.lat) * rad) * 6371000;
  };
  // Stops within this distance count as one spot.
  const sameSpot = 30;

  // The zoom at which the nearest other place fits within reach pixels.
  function zoomFor(s, reach) {
    const away = stops.map((o) => metres(s, o)).filter((d) => d > 60);
    if (!away.length) return 13;
    const perPixel = Math.min(...away) / reach;
    const zoom = Math.log2((78271.5 * Math.cos((s.lat * Math.PI) / 180)) / perPixel);
    return Math.max(8, Math.min(14.5, zoom));
  }

  function bounds(list) {
    const b = new gl.LngLatBounds();
    for (const s of list) b.extend(at(s));
    return b;
  }

  function wholeTrip(map, padding, duration) {
    map.fitBounds(bounds(stops), { padding, duration, maxZoom: 14 });
  }

  function addRoute(map, colours, width) {
    if (stops.length < 2) return;
    map.addSource('route', { type: 'geojson', data: { type: 'Feature', properties: {}, geometry: { type: 'LineString', coordinates: stops.map(at) } } });
    const layout = { 'line-join': 'round', 'line-cap': 'round' };
    map.addLayer({ id: 'route-edge', type: 'line', source: 'route', layout, paint: { 'line-color': colours.ink, 'line-width': width + 3 } });
    map.addLayer({ id: 'route', type: 'line', source: 'route', layout, paint: { 'line-color': colours.accent, 'line-width': width } });
  }

  // ---- the corner map ----

  const pins = () => ({
    type: 'FeatureCollection',
    // The current stop is drawn last, on top of any at the same spot.
    features: [...stops].sort((a, b) => (a.index === current) - (b.index === current))
      .map((s) => ({ type: 'Feature', properties: { here: s.index === current }, geometry: { type: 'Point', coordinates: at(s) } })),
  });

  function frameMini(duration) {
    const s = slides[current];
    if (located(s)) mini.easeTo({ center: at(s), zoom: zoomFor(s, 50), offset: [0, -8], duration });
    else wholeTrip(mini, { top: 14, bottom: 26, left: 16, right: 16 }, duration);
  }

  async function start() {
    const colours = albumMap.theme(corner);
    try {
      gl = await albumMap.load();
      const map = await albumMap.create({ container: corner.querySelector('.map-canvas'), interactive: false, bounds: bounds(stops), fitBoundsOptions: { padding: 18, maxZoom: 14 } }, colours);
      addRoute(map, colours, 2.5);
      map.addSource('pins', { type: 'geojson', data: pins() });
      map.addLayer({
        id: 'pins', type: 'circle', source: 'pins',
        paint: {
          'circle-radius': ['case', ['get', 'here'], 7, 4],
          'circle-color': ['case', ['get', 'here'], colours.dot, colours.accent],
          'circle-stroke-color': ['case', ['get', 'here'], colours.accent, colours.ink],
          'circle-stroke-width': ['case', ['get', 'here'], 5, 2],
        },
      });
      mini = map;
      corner.classList.add('is-ready');
      map.resize();
      frameMini(0);
    } catch {
      // The drawn map, where the trip has one, stays as it was.
      corner.remove();
    }
  }

  // ---- the full-screen map ----

  const padding = () => {
    const small = dialog.clientWidth < 600;
    return { top: small ? 90 : 100, bottom: small ? 120 : 130, left: small ? 44 : 90, right: small ? 70 : 100 };
  };

  function here(duration) {
    const s = slides[current];
    if (!located(s)) return wholeTrip(full, padding(), duration);
    full.easeTo({ center: at(s), zoom: zoomFor(s, Math.min(dialog.clientWidth, dialog.clientHeight) / 4), duration });
  }

  function pin(className, label, text, click) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'map-pin ' + className;
    b.setAttribute('aria-label', label);
    const face = document.createElement('span');
    face.textContent = text;
    b.append(face);
    b.addEventListener('click', (e) => {
      e.stopPropagation();
      click();
    });
    return b;
  }

  function place(key, lngLat, offset, make) {
    let m = markers.get(key);
    if (!m) {
      m = new gl.Marker({ element: make(), offset }).setLngLat(lngLat).addTo(full);
      markers.set(key, m);
    }
    return m;
  }

  // Draws a pin per stop. Pins that would overlap become one numbered pin that
  // zooms in; those at the very same spot fan out round it once close enough.
  function draw() {
    if (!full) return;
    const groups = [];
    const ordered = [...stops].sort((a, b) => (b.index === current) - (a.index === current));
    for (const s of ordered) {
      const p = full.project(at(s));
      const g = groups.find((x) => Math.hypot(x.p.x - p.x, x.p.y - p.y) < 32);
      if (g) g.list.push(s);
      else groups.push({ p, list: [s] });
    }
    const keep = new Set();
    const one = (s, lngLat, offset) => {
      const key = `s${s.index}:${offset}`;
      keep.add(key);
      const m = place(key, lngLat, offset, () => pin('is-stop', `${s.title}, ${s.dayLabel}`, '', () => select(s.index)));
      const el = m.getElement();
      el.dataset.index = s.index;
      el.classList.toggle('is-here', s.index === current);
      el.classList.toggle('is-picked', s.index === selected);
    };
    for (const { list } of groups) {
      const first = list[0];
      const together = list.every((s) => metres(first, s) <= sameSpot);
      if (list.length === 1) {
        one(first, at(first), [0, 0]);
      } else if (together && full.getZoom() >= 13.5) {
        const radius = Math.max(26, list.length * 7);
        const inOrder = [...list].sort((a, b) => a.index - b.index);
        inOrder.forEach((s, i) => {
          const angle = (2 * Math.PI * i) / list.length - Math.PI / 2 - (list.length === 2 ? Math.PI / 2 : 0);
          one(s, at(first), [Math.round(radius * Math.cos(angle)), Math.round(radius * Math.sin(angle))]);
        });
      } else {
        const key = 'g' + list.map((s) => s.index).sort((a, b) => a - b).join('-');
        keep.add(key);
        const m = place(key, at(first), [0, 0], () => pin('is-group', `${list.length} moments here. Zoom in`, String(list.length), () => open(list)));
        const el = m.getElement();
        el.dataset.members = list.map((s) => s.index).join(' ');
        el.classList.toggle('is-here', list.some((s) => s.index === current));
      }
    }
    for (const [key, m] of markers) {
      if (!keep.has(key)) {
        m.remove();
        markers.delete(key);
      }
    }
  }

  // Zooms in until the stops of a numbered pin come apart.
  function open(list) {
    hideCard();
    const focused = document.activeElement?.classList.contains('map-pin');
    full.once('moveend', () => {
      draw();
      if (focused) $(`.map-pin[data-index="${list[0].index}"]`)?.focus();
    });
    const duration = albumMap.duration();
    if (list.every((s) => metres(list[0], s) <= sameSpot)) {
      full.easeTo({ center: at(list[0]), zoom: Math.max(16, full.getZoom()), duration });
    } else {
      full.fitBounds(bounds(list), { padding: padding(), maxZoom: 17, duration });
    }
  }

  function select(k) {
    const s = slides[k];
    selected = k;
    const photo = $('.map-card-photo');
    photo.hidden = !s.hasImage;
    if (s.hasImage) {
      photo.src = s.image.Thumb || s.image.URL;
      photo.alt = s.image.Alt;
      photo.style.objectPosition = s.image.Position;
    }
    $('.map-card-title').textContent = s.title;
    $('.map-card-when').textContent = [s.dayLabel, s.when].filter(Boolean).join(', ');
    $('.map-card-where').textContent = s.place;
    card.hidden = false;
    draw();
    // Lift the map if the card would cover the pin.
    const below = full.project(at(s)).y - (card.getBoundingClientRect().top - 40);
    const beside = full.project(at(s)).x - (card.getBoundingClientRect().right + 30);
    if (below > 0 && beside < 0) full.panBy([0, below], { duration: albumMap.duration() });
    $('.map-go').focus({ preventScroll: true });
  }

  function hideCard() {
    card.hidden = true;
    selected = -1;
    draw();
  }

  function label() {
    const s = slides[current];
    $('.map-now').textContent = `${current + 1} of ${slides.length}: ${s.short}` + (located(s) ? '' : ' (no location)');
    $('[data-map="prev"]').disabled = current === 0;
    $('[data-map="next"]').disabled = current === slides.length - 1;
  }

  async function makeFull() {
    if (full || loading) return;
    loading = true;
    const colours = albumMap.theme(corner);
    const status = $('.map-now');
    status.textContent = 'Loading the map';
    try {
      const map = await albumMap.create({ container: $('.map-full'), bounds: bounds(stops), fitBoundsOptions: { padding: padding(), maxZoom: 14 } }, colours);
      map.addControl(new gl.AttributionControl({ compact: false }), 'bottom-right');
      addRoute(map, colours, 4);
      full = map;
      map.on('moveend', draw);
      map.on('click', hideCard);
      map.resize();
      here(0);
      draw();
      label();
    } catch {
      status.textContent = 'The map could not be loaded';
    }
    loading = false;
  }

  function expand() {
    document.dispatchEvent(new CustomEvent('album:pause'));
    dialog.showModal();
    $('.map-close').focus();
    card.hidden = true;
    selected = -1;
    if (full) {
      full.resize();
      here(0);
      draw();
      label();
    } else {
      makeFull();
    }
  }

  function step(by) {
    const k = current + by;
    if (k < 0 || k >= slides.length) return;
    document.dispatchEvent(new CustomEvent('album:goto', { detail: k }));
  }

  const actions = {
    trip: () => { hideCard(); wholeTrip(full, padding(), albumMap.duration()); },
    here: () => { hideCard(); here(albumMap.duration()); },
    in: () => full.zoomIn({ duration: albumMap.duration() }),
    out: () => full.zoomOut({ duration: albumMap.duration() }),
    close: () => dialog.close(),
    dismiss: () => {
      const k = selected;
      hideCard();
      ($(`.map-pin[data-index="${k}"]`) ?? $('.map-close')).focus();
    },
    go: () => {
      const k = selected;
      dialog.close();
      document.dispatchEvent(new CustomEvent('album:goto', { detail: k }));
    },
    prev: () => step(-1),
    next: () => step(1),
  };

  dialog.addEventListener('click', (e) => {
    const name = e.target.closest('[data-map]')?.dataset.map;
    // Until the map is there, only closing and stepping mean anything.
    if (name && (full || ['close', 'prev', 'next'].includes(name))) actions[name]();
  });
  // The arrows move between moments, except on the map itself, which they pan.
  dialog.addEventListener('keydown', (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey || e.target.closest('.maplibregl-canvas-container')) return;
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
    e.preventDefault();
    step(e.key === 'ArrowLeft' ? -1 : 1);
  });
  dialog.addEventListener('close', () => opener.focus());
  opener.addEventListener('click', expand);

  document.addEventListener('album:slide', (e) => {
    current = e.detail;
    if (mini) {
      mini.getSource('pins').setData(pins());
      frameMini(albumMap.duration());
    }
    if (dialog.open && full) {
      card.hidden = true;
      selected = -1;
      const s = slides[current];
      if (located(s)) here(albumMap.duration());
      draw();
      label();
    }
  });

  // The corner map can be put away, and stays so until asked for again.
  const toggle = document.querySelector('.map-toggle');
  const fold = (folded) => {
    corner.parentElement.classList.toggle('is-folded', folded);
    toggle.setAttribute('aria-expanded', String(!folded));
  };
  fold(remembered() === 'folded');
  toggle.addEventListener('click', () => {
    const folded = !corner.parentElement.classList.contains('is-folded');
    fold(folded);
    remember(folded ? 'folded' : 'open');
  });

  // The slideshow appears first; the map follows.
  const later = () => (window.requestIdleCallback ?? setTimeout)(start, { timeout: 1000 });
  if (document.readyState === 'complete') later();
  else window.addEventListener('load', later, { once: true });
})();
