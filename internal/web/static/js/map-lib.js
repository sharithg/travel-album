// Loads MapLibre only when a map is wanted, and styles OpenFreeMap's base maps
// with the page's theme. Used by map.js and map-picker.js.
window.albumMap = (() => {
  const vendor = '/static/vendor/maplibre/6.23.1/';
  const styles = 'https://tiles.openfreemap.org/styles/';
  // The tile service is told nothing about the page that asks.
  const quiet = { referrerPolicy: 'no-referrer' };
  const calm = matchMedia('(prefers-reduced-motion: reduce)');
  let library = null;
  const fetched = {};

  function load() {
    library ??= (async () => {
      if (!document.createElement('canvas').getContext('webgl2')) throw new Error('no WebGL');
      const css = document.createElement('link');
      css.rel = 'stylesheet';
      css.href = vendor + 'maplibre-gl.css';
      const styled = new Promise((ok, fail) => { css.onload = ok; css.onerror = fail; });
      document.head.append(css);
      const [gl] = await Promise.all([import(vendor + 'maplibre-gl.mjs'), styled]);
      gl.setWorkerUrl(vendor + 'maplibre-gl-worker.mjs');
      return gl;
    })();
    return library;
  }

  function baseStyle(name) {
    fetched[name] ??= fetch(styles + name, { ...quiet, signal: AbortSignal.timeout(10000) })
      .then((r) => {
        if (!r.ok) throw new Error('map style unavailable');
        return r.json();
      })
      .catch((err) => {
        delete fetched[name];
        throw err;
      });
    return fetched[name].then((s) => structuredClone(s));
  }

  const rgb = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
  const mix = (a, b, k) => {
    const y = rgb(b);
    return '#' + rgb(a).map((v, i) => Math.round(v + (y[i] - v) * k).toString(16).padStart(2, '0')).join('');
  };
  const isDark = (hex) => {
    const [r, g, b] = rgb(hex);
    return 0.299 * r + 0.587 * g + 0.114 * b < 128;
  };

  // The trip theme's colours as set on el, or null on pages without a theme.
  function theme(el) {
    const css = getComputedStyle(el);
    const t = {};
    for (const name of ['bg', 'text', 'soft', 'accent', 'ink', 'sea', 'land', 'dot']) {
      t[name] = css.getPropertyValue('--t-' + name).trim();
    }
    return t.bg ? t : null;
  }

  // Road number badges are not needed here, and their filters warn on some roads.
  function withoutShields(s) {
    s.layers = s.layers.filter((l) => !l.id.includes('shield'));
    return s;
  }

  // A dark or light base map by the theme's background, tinted with its colours.
  async function style(t) {
    if (!t) return withoutShields(await baseStyle('positron'));
    const dark = isDark(t.bg);
    const s = await baseStyle(dark ? 'dark' : 'positron');
    const land = dark ? mix(t.bg, '#ffffff', 0.07) : t.land;
    withoutShields(s);
    for (const layer of s.layers) {
      const paint = (layer.paint ??= {});
      const from = layer['source-layer'];
      if (layer.type === 'background') {
        paint['background-color'] = land;
      } else if (layer.type === 'fill' && from === 'water') {
        paint['fill-color'] = t.sea;
      } else if (!dark) {
        continue;
      } else if (layer.type === 'fill') {
        paint['fill-color'] = from === 'building' ? mix(land, '#ffffff', 0.06) : mix(land, '#000000', 0.14);
        delete paint['fill-pattern'];
      } else if (layer.type === 'line') {
        paint['line-color'] = from === 'waterway' ? t.sea : mix(land, '#ffffff', from === 'boundary' ? 0.35 : 0.17);
      } else if (layer.type === 'symbol') {
        paint['text-color'] = t.soft;
        paint['text-halo-color'] = land;
        paint['text-halo-width'] = 1.4;
      }
    }
    return s;
  }

  // Metres between two stops; close enough at the distances that matter here.
  const metres = (a, b) => {
    const rad = Math.PI / 180;
    const x = (b.lng - a.lng) * rad * Math.cos(((a.lat + b.lat) / 2) * rad);
    return Math.hypot(x, (b.lat - a.lat) * rad) * 6371000;
  };
  // Whether stops are so close that they count as one spot.
  const together = (list) => list.every((s) => metres(list[0], s) <= 30);

  // Where the pins of stops {lng, lat, index} go at the map's zoom. A stop alone
  // gets {stop, lngLat, offset}. Stops that would overlap get one {group, ...},
  // at the place of the first; those at the very same spot fan out round it once
  // close enough.
  function spread(map, stops) {
    const groups = [];
    for (const s of stops) {
      const p = map.project([s.lng, s.lat]);
      const g = groups.find((x) => Math.hypot(x.p.x - p.x, x.p.y - p.y) < 32);
      if (g) g.list.push(s);
      else groups.push({ p, list: [s] });
    }
    return groups.flatMap(({ list }) => {
      const lngLat = [list[0].lng, list[0].lat];
      if (list.length === 1) return [{ stop: list[0], lngLat, offset: [0, 0] }];
      if (!together(list) || map.getZoom() < 13.5) return [{ group: list, lngLat, offset: [0, 0] }];
      const radius = Math.max(26, list.length * 7);
      return [...list].sort((a, b) => a.index - b.index).map((stop, i) => {
        const angle = (2 * Math.PI * i) / list.length - Math.PI / 2 - (list.length === 2 ? Math.PI / 2 : 0);
        return { stop, lngLat, offset: [Math.round(radius * Math.cos(angle)), Math.round(radius * Math.sin(angle))] };
      });
    });
  }

  // Makes a map, and resolves once it has drawn real tiles. It rejects, and
  // leaves nothing behind, if WebGL, the network or the tiles are missing.
  async function create(options, colours) {
    const gl = await load();
    const map = new gl.Map({
      style: await style(colours),
      attributionControl: false,
      dragRotate: false,
      pitchWithRotate: false,
      touchPitch: false,
      maxZoom: 18,
      transformRequest: (url) => ({ url, ...quiet }),
      ...options,
    });
    // The styles name a few icons their sprite lacks; draw those as nothing.
    map.setMissingStyleImageResolver(async (id) => map.addImage(id, { width: 1, height: 1, data: new Uint8Array(4) }));
    map.touchZoomRotate.disableRotation();
    map.keyboard.disableRotation();
    return new Promise((ok, fail) => {
      let tiles = false;
      let timer = 0;
      const giveUp = () => {
        clearTimeout(timer);
        map.remove();
        fail(new Error('map tiles unavailable'));
      };
      // A hidden tab draws nothing, so does not count towards the wait.
      const wait = () => { timer = setTimeout(() => (document.hidden ? wait() : giveUp()), 15000); };
      wait();
      // Without a listener MapLibre logs every failed tile; the fallback covers it.
      map.on('error', () => {});
      map.on('data', (e) => { if (e.dataType === 'source' && e.tile) tiles = true; });
      map.once('load', () => {
        if (!tiles) return giveUp();
        clearTimeout(timer);
        ok(map);
      });
    });
  }

  return { load, create, theme, metres, together, spread, duration: () => (calm.matches ? 0 : 600) };
})();
