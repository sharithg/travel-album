// The Map tab: a live map beside the moments of a day. The list and the day
// selector are ordinary links; this script adds the map and selects in place.
// The map's element is kept while album.js swaps the page around it.
(() => {
  let box = document.querySelector('.mapbox');
  if (!box) return;
  const $ = (sel) => box.querySelector(sel);
  const markers = new Map();
  let gl = null;
  let map = null;
  let colours = null;
  let data = read();
  let selected = document.querySelector('.stop.active')?.dataset.id ?? '';
  let pinned = false; // the selection was made on the map, so it shows its card

  box.hidden = false;

  // What the page shows: every stop of the trip, and the cards of the day.
  function read() {
    const view = document.querySelector('.mapview');
    const day = Number(view.dataset.day);
    const trip = view.dataset.view === 'trip';
    const all = JSON.parse(document.getElementById('stops')?.textContent ?? '[]')
      .map(([d, lng, lat, id]) => ({ day: d, lng, lat, id }));
    const mine = [...view.querySelectorAll('.stop[data-lat]')].map((card, index) => ({
      index,
      id: card.dataset.id,
      lat: Number(card.dataset.lat),
      lng: Number(card.dataset.lng),
      title: card.querySelector('.pick').textContent,
    }));
    return { trip, day, date: view.dataset.date, all, mine, quiet: trip ? all : all.filter((s) => s.day !== day) };
  }

  const at = (s) => [s.lng, s.lat];
  const card = (id) => [...document.querySelectorAll('.stop')].find((c) => c.dataset.id === id);

  function bounds(list) {
    const b = new gl.LngLatBounds();
    for (const s of list) b.extend(at(s));
    return b;
  }

  const padding = () => {
    const wide = box.clientWidth >= 500;
    return { top: wide ? 70 : 34, bottom: wide ? 60 : 44, left: wide ? 60 : 30, right: 76 };
  };

  // The day's stops, or the whole trip where it has none or is asked for.
  function fit(duration) {
    const list = data.mine.length ? data.mine : data.all;
    map.fitBounds(bounds(list), { padding: padding(), maxZoom: 14, duration });
  }

  const line = (list) => ({
    type: 'FeatureCollection',
    features: list.length < 2 ? [] : [{ type: 'Feature', properties: {}, geometry: { type: 'LineString', coordinates: list.map(at) } }],
  });
  const points = (list) => ({
    type: 'FeatureCollection',
    features: list.map((s) => ({ type: 'Feature', properties: { id: s.id }, geometry: { type: 'Point', coordinates: at(s) } })),
  });

  function addLayers() {
    const layout = { 'line-join': 'round', 'line-cap': 'round' };
    for (const name of ['trip', 'edge', 'dots']) map.addSource(name, { type: 'geojson', data: line([]) });
    map.addSource('day', { type: 'geojson', data: line([]) });
    map.addLayer({ id: 'trip', type: 'line', source: 'trip', layout, paint: { 'line-color': colours.accent, 'line-width': 2.5 } });
    map.addLayer({ id: 'dots', type: 'circle', source: 'dots', paint: { 'circle-color': colours.accent, 'circle-stroke-color': colours.ink } });
    map.addLayer({ id: 'day-edge', type: 'line', source: 'day', layout, paint: { 'line-color': colours.ink, 'line-width': 7 } });
    map.addLayer({ id: 'day', type: 'line', source: 'day', layout, paint: { 'line-color': colours.accent, 'line-width': 4 } });
  }

  // Loads the sources for the day on show. The rest of the trip is quieter.
  function fill() {
    map.getSource('trip').setData(line(data.all));
    map.getSource('day').setData(line(data.mine));
    map.getSource('dots').setData(points(data.quiet));
    const strong = data.trip;
    map.setPaintProperty('trip', 'line-opacity', strong ? 1 : 0.35);
    map.setPaintProperty('dots', 'circle-radius', strong ? 6 : 4);
    map.setPaintProperty('dots', 'circle-opacity', strong ? 1 : 0.55);
    map.setPaintProperty('dots', 'circle-stroke-width', strong ? 2 : 1);
    map.setPaintProperty('dots', 'circle-stroke-opacity', strong ? 1 : 0.55);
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

  // A pin per stop of the day; see albumMap.spread for those that overlap.
  function draw() {
    if (!map) return;
    const keep = new Set();
    const place = (key, lngLat, offset, make) => {
      keep.add(key);
      let m = markers.get(key);
      if (!m) {
        m = new gl.Marker({ element: make(), offset }).setLngLat(lngLat).addTo(map);
        markers.set(key, m);
      }
      return m.getElement();
    };
    const ordered = [...data.mine].sort((a, b) => (b.id === selected) - (a.id === selected));
    for (const { stop, group, lngLat, offset } of albumMap.spread(map, ordered)) {
      if (stop) {
        const el = place(`s${stop.id}:${lngLat}:${offset}`, lngLat, offset,
          () => pin('is-stop', stop.title, '', () => choose(stop.id)));
        el.dataset.id = stop.id;
        el.classList.toggle('is-here', stop.id === selected);
        el.setAttribute('aria-pressed', String(stop.id === selected));
      } else {
        const el = place(`g${group.map((s) => s.id).sort().join()}:${lngLat}`, lngLat, offset,
          () => pin('is-group', `${group.length} moments here. Zoom in`, String(group.length), () => open(group)));
        el.dataset.members = group.map((s) => s.id).join(' ');
        el.classList.toggle('is-here', group.some((s) => s.id === selected));
      }
    }
    for (const [key, m] of markers) {
      if (!keep.has(key)) {
        m.remove();
        markers.delete(key);
      }
    }
  }

  function clearPins() {
    for (const m of markers.values()) m.remove();
    markers.clear();
  }

  // Zooms in until the stops of a numbered pin come apart.
  function open(list) {
    const focused = document.activeElement?.classList.contains('map-pin');
    map.once('moveend', () => {
      draw();
      if (focused) $(`.map-pin[data-id="${CSS.escape(list[0].id)}"]`)?.focus();
    });
    const duration = albumMap.duration();
    if (albumMap.together(list)) map.easeTo({ center: at(list[0]), zoom: Math.max(16, map.getZoom()), duration });
    else map.fitBounds(bounds(list), { padding: padding(), maxZoom: 17, duration });
  }

  // Brings the pin of a moment chosen in the list into view and out of a group.
  function reveal(id) {
    const stop = data.mine.find((s) => s.id === id);
    if (!map || !stop) return;
    const grouped = albumMap.spread(map, data.mine).find((x) => x.group?.includes(stop));
    const duration = albumMap.duration();
    if (grouped) {
      const near = data.mine.map((o) => albumMap.metres(stop, o)).filter((d) => d > 30);
      // The zoom at which the nearest other place is 60 pixels off.
      const apart = near.length ? Math.log2((78271.5 * Math.cos((stop.lat * Math.PI) / 180) * 60) / Math.min(...near)) : 16;
      map.easeTo({ center: at(stop), zoom: Math.max(map.getZoom(), Math.min(16, apart)), duration });
    } else if (!map.getBounds().contains(at(stop))) {
      map.easeTo({ center: at(stop), duration });
    }
  }

  function callout() {
    const panel = $('.map-card');
    const shown = card(selected);
    panel.hidden = !(map && pinned && shown?.dataset.lat);
    if (panel.hidden) return;
    $('.map-card-title').textContent = shown.querySelector('.pick').textContent;
    $('.map-card-when').textContent = shown.querySelector('.meta').textContent.trim();
    $('.map-go').href = shown.querySelector('.go').getAttribute('href');
  }

  // Lifts the map if the card covers the chosen pin.
  function uncover() {
    const panel = $('.map-card');
    const stop = data.mine.find((s) => s.id === selected);
    if (!stop || panel.hidden) return;
    const p = map.project(at(stop));
    const below = p.y - (panel.offsetTop - 30);
    if (below > 0 && p.x < panel.offsetLeft + panel.offsetWidth + 30) map.panBy([0, below], { duration: albumMap.duration() });
  }

  // Keeps the position in the address, and in the links that carry it. A choice
  // replaces the entry, so Back leaves the day rather than undoing each one.
  function remember() {
    const name = (url) => {
      url.searchParams.set('day', data.date);
      if (url.searchParams.get('m') !== selected) url.searchParams.delete('p');
      if (selected) url.searchParams.set('m', selected);
      else url.searchParams.delete('m');
      return url.pathname + url.search;
    };
    history.replaceState(history.state, '', name(new URL(location.href)));
    for (const a of document.querySelectorAll('.album-tabs a, .album-show, .day-bar-all')) {
      a.setAttribute('href', name(new URL(a.href)));
    }
  }

  function mark() {
    for (const c of document.querySelectorAll('.stop')) {
      const on = c.dataset.id === selected;
      c.classList.toggle('active', on);
      c.querySelector('.pick').toggleAttribute('aria-current', on);
      if (on) c.querySelector('.pick').setAttribute('aria-current', 'true');
    }
  }

  // Selects a moment; fromMap says a pin was used rather than a card.
  function choose(id, fromMap = true) {
    selected = id;
    pinned = fromMap;
    mark();
    remember();
    draw();
    callout();
    if (fromMap) {
      uncover();
      card(id)?.scrollIntoView({ block: 'nearest' });
      $('.map-go').focus({ preventScroll: true });
    } else {
      reveal(id);
    }
  }

  function dismiss() {
    const id = selected;
    selected = '';
    mark();
    remember();
    draw();
    callout();
    $(`.map-pin[data-id="${CSS.escape(id)}"]`)?.focus();
  }

  // A quiet dot opens its day. Dots too close to tell apart are zoomed into.
  function tapped(e) {
    const { x, y } = e.point;
    const found = map.queryRenderedFeatures([[x - 14, y - 14], [x + 14, y + 14]], { layers: ['dots'] });
    const ids = new Set(found.map((f) => f.properties.id));
    const near = data.quiet.filter((s) => ids.has(s.id));
    if (!near.length) {
      if (selected && pinned) {
        pinned = false;
        callout();
      }
      return;
    }
    if (near.length > 1 && !albumMap.together(near) && map.getZoom() < 16) {
      map.fitBounds(bounds(near), { padding: padding(), maxZoom: 17, duration: albumMap.duration() });
      return;
    }
    const url = new URL(location.href);
    const day = document.querySelectorAll('.days .day:not(.day-bar-all)')[near[0].day];
    url.search = new URL(day.href).search;
    url.searchParams.set('m', near[0].id);
    pinned = true;
    document.dispatchEvent(new CustomEvent('album:visit', { detail: url }));
  }

  function fail() {
    box.classList.add('is-failed');
    $('.map-state').textContent = 'The map could not be loaded. The list still works.';
  }

  const empty = () => {
    $('.map-state').textContent = !data.trip && !data.mine.length ? 'No stops with a location on this day' : '';
  };

  async function start() {
    try {
      colours = albumMap.theme(box);
      gl = await albumMap.load();
      const made = await albumMap.create({
        container: $('.map-canvas'),
        bounds: bounds(data.all),
        fitBoundsOptions: { padding: padding(), maxZoom: 14 },
        // On a touch screen one finger still scrolls the page.
        cooperativeGestures: matchMedia('(pointer: coarse)').matches,
      }, colours);
      made.addControl(new gl.AttributionControl({ compact: false }), 'bottom-right');
      map = made;
      addLayers();
      fill();
      map.on('moveend', draw);
      map.on('click', tapped);
      map.resize();
      fit(0);
      if (selected) reveal(selected);
      draw();
      callout();
      empty();
    } catch {
      fail();
    }
  }

  document.addEventListener('click', (e) => {
    const action = e.target.closest('[data-view-map]')?.dataset.viewMap;
    if (action === 'dismiss') return dismiss();
    if (action && map) {
      if (action === 'fit') fit(albumMap.duration());
      else map[action === 'in' ? 'zoomIn' : 'zoomOut']({ duration: albumMap.duration() });
      return;
    }
    const pick = e.target.closest('.pick');
    if (!pick || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    choose(pick.closest('.stop').dataset.id, false);
  });
  box.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && !$('.map-card').hidden) dismiss();
  });

  // album.js has swapped in another day, keeping the map's element.
  document.addEventListener('album:swap', () => {
    box = document.querySelector('.mapbox') ?? box;
    data = read();
    selected = document.querySelector('.stop.active')?.dataset.id ?? '';
    const view = document.querySelector('.mapview');
    // A long list may have left the new one above the screen.
    if (document.activeElement === document.body) document.getElementById('day-heading')?.focus({ preventScroll: true });
    if (view.getBoundingClientRect().top < 0) view.scrollIntoView();
    if (!map) return;
    map.stop();
    clearPins();
    map.resize();
    fill();
    fit(albumMap.duration());
    if (selected) reveal(selected);
    map.once('idle', draw);
    draw();
    callout();
    empty();
  });

  // The page appears first; the map follows.
  const later = () => (window.requestIdleCallback ?? setTimeout)(start, { timeout: 1000 });
  if (document.readyState === 'complete') later();
  else window.addEventListener('load', later, { once: true });
})();
