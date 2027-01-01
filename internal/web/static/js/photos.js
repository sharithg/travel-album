// Ticks or unticks every photo on the page.
const all = document.querySelector('.select-all');
const boxes = [...document.querySelectorAll('input[name="photo"]')];
all.hidden = false;
all.addEventListener('click', () => {
  const on = boxes.some((box) => !box.checked);
  for (const box of boxes) box.checked = on;
  all.textContent = on ? 'Untick all on this page' : 'Tick all on this page';
});
