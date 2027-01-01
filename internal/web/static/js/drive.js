// Keeps a running sync's numbers up to date, then reloads to show the outcome.
const card = document.querySelector('.sync[data-running="true"]');

if (card) {
  const bar = card.querySelector('progress');
  const state = card.querySelector('.state');
  const poll = async () => {
    try {
      const response = await fetch(card.dataset.status, { headers: { Accept: 'application/json' } });
      if (!response.ok) throw new Error(response.status);
      const s = await response.json();
      if (!s.running) {
        const url = new URL(location.href);
        url.searchParams.delete('msg'); // keeps the place in the album
        location.replace(url.pathname + url.search);
        return;
      }
      for (const el of card.querySelectorAll('[data-count]')) el.textContent = s[el.dataset.count];
      if (state.textContent !== s.label) state.textContent = s.label;
      bar.hidden = !s.found;
      bar.max = s.found || 1;
      bar.value = s.done;
    } catch {
      // The app may be restarting; try again.
    }
    setTimeout(poll, 1500);
  };
  setTimeout(poll, 1000);
}
