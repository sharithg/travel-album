// "Set on map" in the edit screen's place panel. The latitude and longitude
// fields are the value; without this script they are typed by hand.
(() => {
  const picker = document.querySelector('.picker');
  if (!picker || !window.albumMap) return;
  const $ = (sel) => picker.querySelector(sel);
  const lat = document.getElementById('lat');
  const lng = document.getElementById('lng');
  const chosen = document.getElementById('pin');
  const open = $('.picker-open');
  const box = $('.picker-box');
  const status = $('.picker-status');
  let map = null;
  let marker = null;
  let gl = null;
  let loading = false;

  // The typed position, or null.
  function typed() {
    const a = Number(lat.value.trim() || NaN);
    const b = Number(lng.value.trim() || NaN);
    if (!(Math.abs(a) <= 90 && Math.abs(b) <= 180) || (a === 0 && b === 0)) return null;
    return [b, a];
  }

  function show() {
    if (!map) return;
    const p = typed();
    if (!p) {
      marker?.remove();
      marker = null;
      return;
    }
    if (!marker) {
      const el = document.createElement('div');
      el.className = 'picker-pin';
      marker = new gl.Marker({ element: el, draggable: true }).setLngLat(p).addTo(map);
      marker.on('dragend', () => set(marker.getLngLat()));
    }
    marker.setLngLat(p);
  }

  function set(where) {
    const w = where.wrap();
    lat.value = w.lat.toFixed(6);
    lng.value = w.lng.toFixed(6);
    chosen.value = 'set';
    status.textContent = 'Pin set. Save the moment to keep it.';
    show();
  }

  async function start() {
    if (map || loading) return;
    loading = true;
    status.textContent = 'Loading the map';
    try {
      gl = await albumMap.load();
      const at = typed();
      const near = picker.dataset.near ? picker.dataset.near.split(',').map(Number).reverse() : null;
      const m = await albumMap.create({ container: $('.picker-map'), center: at ?? near ?? [0, 20], zoom: at ? 14 : near ? 8 : 0.5 });
      m.addControl(new gl.NavigationControl({ showCompass: false }), 'top-right');
      m.addControl(new gl.AttributionControl({ compact: false }), 'bottom-right');
      m.on('click', (e) => set(e.lngLat));
      map = m;
      status.textContent = '';
      show();
    } catch {
      box.hidden = true;
      open.hidden = true;
      status.textContent = 'The map could not be loaded. You can type the latitude and longitude.';
    }
    loading = false;
  }

  open.addEventListener('click', () => {
    box.hidden = !box.hidden;
    open.setAttribute('aria-expanded', String(!box.hidden));
    open.textContent = box.hidden ? 'Set on map' : 'Hide map';
    if (box.hidden) return;
    if (map) {
      map.resize();
      show();
    } else {
      start();
    }
  });
  $('.picker-clear').addEventListener('click', () => {
    lat.value = '';
    lng.value = '';
    chosen.value = 'set';
    status.textContent = 'Position cleared. Save the moment to keep the change.';
    show();
  });
  $('.picker-centre').addEventListener('click', () => { if (map) set(map.getCenter()); });
  for (const field of [lat, lng]) {
    field.addEventListener('input', () => {
      chosen.value = 'set';
      show();
      const p = typed();
      if (p) map?.jumpTo({ center: p });
    });
  }
  picker.hidden = false;
})();
