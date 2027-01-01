// The "Play slideshow" form: opened over the page as a dialog, its counts and
// times kept up with the choices, and the mode and speed remembered. Without
// this script the links open it as a page.
(() => {
  const remembered = (key) => { try { return localStorage.getItem(key); } catch { return null; } };
  const remember = (key, v) => { try { localStorage.setItem(key, v); } catch { /* not kept */ } };

  // As duration in playback.go.
  function duration(seconds) {
    if (seconds < 60) return `${seconds} sec`;
    const m = Math.round(seconds / 60);
    if (m < 60) return `${m} min`;
    return m % 60 ? `${Math.floor(m / 60)} hr ${m % 60} min` : `${m / 60} hr`;
  }

  function wire(form) {
    const { scope, speed } = form.elements;
    const modes = [...form.querySelectorAll('input[name="mode"]')];
    const choose = (select, v) => { if ([...select.options].some((o) => o.value === v)) select.value = v; };
    // What the address did not ask for is as it was last time.
    if (!('asked' in form.dataset)) {
      const last = modes.find((m) => m.value === remembered('album.mode'));
      if (last) last.checked = true;
    }
    if (!('timed' in form.dataset)) choose(speed, remembered('album.seconds'));

    const update = () => {
      for (const m of modes) {
        const n = Number(m.dataset[scope.value]);
        const option = m.closest('.option');
        option.querySelector('.option-count').textContent = `${n} photo${n === 1 ? '' : 's'}`;
        option.querySelector('.option-time').textContent = duration(n * Number(speed.value));
      }
    };
    update();
    form.addEventListener('change', update);
    form.addEventListener('submit', () => {
      remember('album.mode', new FormData(form).get('mode'));
      remember('album.seconds', speed.value);
    });
  }

  const page = document.querySelector('.playback-page form');
  if (page) wire(page);

  let opening = false;
  document.addEventListener('click', async (e) => {
    const link = e.target.closest('a[data-play]');
    if (!link || e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    if (opening) return;
    opening = true;
    document.dispatchEvent(new CustomEvent('album:pause'));
    try {
      const response = await fetch(link.href);
      if (!response.ok) throw new Error(response.status);
      const box = new DOMParser().parseFromString(await response.text(), 'text/html').querySelector('.playback');
      const dialog = document.createElement('dialog');
      dialog.className = 'playback-dialog';
      dialog.setAttribute('aria-labelledby', 'playback-title');
      dialog.append(document.adoptNode(box));
      document.body.append(dialog);
      wire(dialog.querySelector('form'));
      dialog.addEventListener('click', (ev) => {
        // Cancel, or a click on the backdrop.
        if (ev.target === dialog || ev.target.closest('.playback-cancel')) {
          ev.preventDefault();
          dialog.close();
        }
      });
      dialog.addEventListener('close', () => {
        dialog.remove();
        if (link.isConnected) link.focus();
      });
      dialog.showModal();
      dialog.querySelector('input[name="mode"]:checked')?.focus();
    } catch {
      location.assign(link.href);
    } finally {
      opening = false;
    }
  });
  // A page brought back by the Back button has no dialog left open.
  addEventListener('pageshow', (e) => {
    if (e.persisted) document.querySelector('.playback-dialog')?.close();
  });
})();
