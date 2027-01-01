// Previews the theme as it is chosen. The server worked out the style of every
// combination; this only looks it up.
const form = document.querySelector('form');
const preview = document.querySelector('.preview');
const styles = JSON.parse(document.getElementById('styles').textContent);
const parts = ['bg', 'line', 'lettering'];
const presets = [...form.querySelectorAll('input[name=preset]')];
const value = (name) => form.querySelector(`input[name=${name}]:checked`)?.value;

// Marks the preset that the three settings add up to, if any, and repaints.
function show() {
  for (const p of presets) p.checked = parts.every((k) => p.dataset[k] === value(k));
  const style = styles[parts.map(value).join(' ')];
  if (style) preview.style.cssText = style;
}

form.addEventListener('change', (e) => {
  if (e.target.name === 'preset') {
    for (const k of parts) form.querySelector(`input[name=${k}][value="${e.target.dataset[k]}"]`).checked = true;
  }
  show();
});
window.addEventListener('pageshow', show);
