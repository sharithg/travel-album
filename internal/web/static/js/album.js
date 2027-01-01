// Switches days and opens gallery pages without a full load. Without this script
// the same controls are ordinary links.
(() => {
  // Brings the current item of a strip into view, moving only the strip.
  function reveal(strip, item) {
    if (!item) return;
    const s = strip.getBoundingClientRect();
    const d = item.getBoundingClientRect();
    if (d.left < s.left || d.right > s.right) strip.scrollLeft += d.left - s.left - (s.width - d.width) / 2;
  }
  function showDay() {
    const strip = document.querySelector('.days');
    if (strip) reveal(strip, strip.querySelector('[aria-current]')?.parentElement);
  }
  function showTab() {
    const strip = document.querySelector('.album-tabs');
    if (strip) reveal(strip, strip.querySelector('[aria-current]'));
  }

  showTab();
  showDay();
  // The moment named in the address, if it is off screen.
  document.querySelector('.card.active, .group.active')?.scrollIntoView({ block: 'nearest' });

  let pending;
  let shown = location.pathname + location.search;

  // Replaces the page's content with that of url. It reports whether it did; a
  // page that cannot be fetched is opened the ordinary way.
  async function swap(url) {
    pending?.abort();
    pending = new AbortController();
    try {
      const response = await fetch(url, { signal: pending.signal });
      if (!response.ok) throw new Error(response.status);
      const next = new DOMParser().parseFromString(await response.text(), 'text/html').querySelector('main');
      const scrolled = document.querySelector('.days')?.scrollLeft ?? 0;
      // A live element, such as the map, moves to its place in the new page.
      const kept = document.querySelector('[data-keep]');
      document.querySelector('main').replaceWith(next);
      if (kept) document.querySelector('[data-keep]')?.replaceWith(kept);
      const strip = document.querySelector('.days');
      if (strip) strip.scrollLeft = scrolled;
      showTab();
      showDay();
      document.dispatchEvent(new CustomEvent('album:swap'));
      return true;
    } catch (err) {
      if (err.name !== 'AbortError') location.assign(url);
      return false;
    }
  }

  document.addEventListener('click', async (e) => {
    const link = e.target.closest('a[data-swap]');
    if (!link || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    const url = new URL(link.href);
    const day = link.classList.contains('day');
    const group = link.closest('.group')?.id;
    if (!await swap(url)) return;
    history.pushState(null, '', url);
    shown = url.pathname + url.search;
    if (day) {
      document.querySelector('.day[aria-current]')?.focus({ preventScroll: true });
      // Stay put unless the new day starts above the screen.
      const heading = document.getElementById('day-heading');
      const bar = document.querySelector('.daybar');
      if (heading && bar && heading.getBoundingClientRect().top < bar.offsetHeight) {
        scrollBy(0, heading.getBoundingClientRect().top - bar.offsetHeight - 22);
      }
    } else if (group) {
      const section = document.getElementById(group);
      // A new page of photos starts at its top.
      section?.scrollIntoView({ block: link.closest('.pager') && !link.classList.contains('less') ? 'start' : 'nearest' });
      section?.querySelector('h3')?.focus({ preventScroll: true });
    }
  });

  // A page may ask to show another position.
  document.addEventListener('album:visit', async (e) => {
    const url = e.detail;
    if (!await swap(url)) return;
    history.pushState(null, '', url);
    shown = url.pathname + url.search;
    document.querySelector('.stop.active')?.scrollIntoView({ block: 'nearest' });
  });

  addEventListener('popstate', () => {
    const here = location.pathname + location.search;
    if (here === shown) return; // only the fragment changed
    shown = here;
    swap(location.href);
  });
})();
