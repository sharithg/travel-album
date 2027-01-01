// Previews chosen photos before they are uploaded.
const form = document.querySelector('form');
const grid = document.querySelector('.photos');
const add = grid.querySelector('.add');
const input = add.querySelector('input');
const status = document.querySelector('.chosen');
const state = ['none', 'single'].filter((c) => grid.classList.contains(c));
form.classList.add('js');

function update() {
  for (const tile of grid.querySelectorAll('.tile.new')) {
    URL.revokeObjectURL(tile.firstChild.src);
    tile.remove();
  }
  const files = [...input.files];
  for (const name of state) grid.classList.toggle(name, files.length === 0);
  for (const file of files) {
    const tile = document.createElement('div');
    tile.className = 'tile new';
    const img = document.createElement('img');
    img.src = URL.createObjectURL(file);
    img.alt = file.name;
    const badge = document.createElement('span');
    badge.className = 'badge';
    badge.textContent = 'New';
    tile.append(img, badge);
    grid.insertBefore(tile, add);
  }
  const n = files.length;
  status.textContent = n ? `${n} new ${n === 1 ? 'photo' : 'photos'} to add when you save` : '';
}

input.addEventListener('change', update);
window.addEventListener('pageshow', update);

// A field in the closed place panel must be visible to report a problem.
form.addEventListener('invalid', (e) => {
  const panel = e.target.closest('details');
  if (panel) panel.open = true;
}, true);
