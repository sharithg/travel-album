// What both slideshows share: a moment's photos, fetched when first needed, and
// where Previous and Next lead. A position is a moment and a photo within it.
window.albumDeck = (slides) => {
  // album.Image has no JSON tags, so its keys are capitalised.
  const covers = slides.map((s) => (s.hasImage ? [{ ...s.image }] : []));
  const lists = new Map();
  const base = location.pathname.replace(/\/(show|play)\/?$/, '/moments/');

  const count = (i) => Math.max(1, slides[i].count);

  // The photos of moment i, cover first. A failed request is tried again later.
  function photos(i) {
    if (slides[i].count <= 1) return Promise.resolve(covers[i]);
    if (!lists.has(i)) {
      lists.set(i, fetch(base + encodeURIComponent(slides[i].id) + '/photos')
        .then((r) => (r.ok ? r.json() : Promise.reject(new Error(r.status))))
        .then((list) => {
          if (!list?.length) return covers[i];
          slides[i].count = list.length; // it may have grown since the page loaded
          return list;
        })
        .catch(() => {
          lists.delete(i);
          return covers[i];
        }));
    }
    return lists.get(i);
  }

  // One step on (by = 1) or back (by = -1), running from moment to moment.
  // It returns null at either end, unless wrap.
  function step({ i, j }, by, wrap) {
    if (j + by >= 0 && j + by < count(i)) return { i, j: j + by };
    let k = i + by;
    if (wrap) k = (k + slides.length) % slides.length;
    if (k < 0 || k >= slides.length) return null;
    return { i: k, j: by > 0 ? 0 : count(k) - 1 };
  }

  const address = (i, photo, j) => {
    const q = new URLSearchParams({ m: slides[i].id });
    if (j > 0 && photo?.ID) q.set('p', photo.ID);
    return '?' + q;
  };

  const preload = (at) => {
    if (at) photos(at.i).then((list) => { if (list[at.j]) new Image().src = list[at.j].URL; });
  };

  // Tall and very wide photos are shown whole; cropping would cut them badly.
  // The album's own sample photos are left as drawn.
  function fitPhoto(img, tallest, widest) {
    const apply = () => {
      const ratio = img.naturalWidth / img.naturalHeight;
      img.classList.toggle('is-whole',
        img.getAttribute('src')?.startsWith('/uploads/') === true && (ratio < tallest || ratio > widest));
    };
    img.addEventListener('load', apply);
    if (img.complete && img.naturalWidth) apply();
  }

  return { count, photos, step, address, preload, fitPhoto };
};
