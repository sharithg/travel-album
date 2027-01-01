// Says how many photos are chosen.
const input = document.getElementById('photos');
const count = document.querySelector('.count');

function update() {
  const n = input.files.length;
  const max = Number(input.dataset.max);
  input.setCustomValidity(n > max ? `Choose at most ${max} photos.` : '');
  count.textContent = n === 0 ? '' : `${n} ${n === 1 ? 'photo' : 'photos'} selected${n > max ? `, which is more than ${max}` : ''}`;
}

input.addEventListener('change', update);
window.addEventListener('pageshow', update);
