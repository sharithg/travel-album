// Which photos the slideshow shows, and in what order. A position is a moment
// (i) and a photo within it (j). Another way of playing a trip only has to
// replace step; photos come from the server a page at a time.
window.albumDeck = (slides, base, mode) => {
  const size = 60; // stripPage on the server
  const pages = new Map(); // "moment:page" -> photos, once they are here
  const asked = new Map(); // the same -> the request

  // A moment without photos still has its one place in the show.
  const count = (i) => Math.max(1, slides[i].count);

  // The next moment that plays after k (by = 1) or before it (by = -1), or -1.
  // Highlights passes over some.
  function beside(k, by) {
    for (k += by; k >= 0 && k < slides.length; k += by) if (!slides[k].skip) return k;
    return -1;
  }

  // One photo on (by = 1) or back (by = -1), running from moment to moment and
  // day to day. Null at either end of the trip.
  function step({ i, j }, by) {
    if (j + by >= 0 && j + by < count(i)) return { i, j: j + by };
    const k = beside(i, by);
    if (k < 0) return null;
    return { i: k, j: by > 0 ? 0 : count(k) - 1 };
  }

  // Photo j of moment i if its page is here, else undefined.
  const peek = (i, j) => pages.get(`${i}:${Math.floor(j / size)}`)?.[j % size];

  // Fetches the page holding photo j of moment i. A failure is tried again
  // when next asked for.
  function load(i, j) {
    if (!slides[i].count) return Promise.resolve();
    const key = `${i}:${Math.floor(j / size)}`;
    if (!asked.has(key)) {
      const q = new URLSearchParams({ from: j, mode });
      if (slides[i].with) q.set('with', slides[i].with);
      asked.set(key, fetch(`${base}${encodeURIComponent(slides[i].id)}/photos?${q}`)
        .then((r) => (r.ok ? r.json() : Promise.reject(new Error(r.status))))
        .then((page) => {
          slides[i].count = page.total; // it may have changed since the page loaded
          pages.set(key, page.photos);
        })
        .catch(() => { asked.delete(key); }));
    }
    return asked.get(key);
  }

  const photo = (i, j) => load(i, j).then(() => peek(i, j));

  return { count, beside, step, peek, load, photo, size };
};
