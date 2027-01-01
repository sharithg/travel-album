// Switches days and opens gallery pages without a full load. Without this script
// the same controls are ordinary links.
(() => {
  // Brings the active day into view, moving only the day selector.
  function showDay() {
    const strip = document.querySelector('.days');
    const day = strip?.querySelector('[aria-current]')?.parentElement;
    if (!day) return;
    const s = strip.getBoundingClientRect();
    const d = day.getBoundingClientRect();
    if (d.left < s.left || d.right > s.right) strip.scrollLeft += d.left - s.left - (s.width - d.width) / 2;
  }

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
      document.querySelector('main').replaceWith(next);
      const strip = document.querySelector('.days');
      if (strip) strip.scrollLeft = scrolled;
      showDay();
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

  addEventListener('popstate', () => {
    const here = location.pathname + location.search;
    if (here === shown) return; // only the fragment changed
    shown = here;
    swap(location.href);
  });
})();
