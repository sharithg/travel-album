// Uploads a large selection a few photos at a time, showing progress. A batch
// that fails is sent again; each file carries a key, so none is added twice.
const form = document.querySelector('form.upload');
const input = form.querySelector('input[type="file"]');
const progress = document.querySelector('.progress');
const state = progress.querySelector('.state');
const bar = progress.querySelector('progress');
const result = document.querySelector('.result');
const list = result.querySelector('.failed');
const retry = result.querySelector('.retry');
const see = result.querySelector('.see');

const batchFiles = 10;
const batchBytes = 30 * 1024 * 1024;
const maxFile = Number(form.dataset.maxFile);

let failed = [];
let added = 0;
let undated = 0;
let busy = false;

const newKey = () => Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');
const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;

function batches(items) {
  const out = [];
  let bytes = 0;
  for (const item of items) {
    const last = out[out.length - 1];
    if (!last || last.length >= batchFiles || bytes + item.file.size > batchBytes) {
      out.push([item]);
      bytes = item.file.size;
    } else {
      last.push(item);
      bytes += item.file.size;
    }
  }
  return out;
}

async function send(batch) {
  const body = new FormData();
  for (const item of batch) {
    body.append('key', item.key);
    body.append('photos', item.file);
  }
  for (let attempt = 1; ; attempt += 1) {
    try {
      const response = await fetch(form.action, { method: 'POST', body, headers: { Accept: 'application/json' } });
      if (response.ok) return await response.json();
      if (response.status < 500) throw new Error(await response.text());
    } catch (error) {
      if (attempt >= 4) throw error;
    }
    if (attempt >= 4) throw new Error('the album did not answer');
    await new Promise((done) => setTimeout(done, 1000 * attempt));
  }
}

async function upload(items) {
  busy = true;
  form.hidden = true;
  result.hidden = true;
  progress.hidden = false;
  failed = [];
  let sent = 0;
  const show = () => {
    state.textContent = `${sent} of ${plural(items.length, 'photo')} uploaded`;
    bar.max = items.length;
    bar.value = sent;
  };
  show();
  const small = [];
  for (const item of items) {
    if (item.file.size > maxFile) {
      failed.push({ item, error: 'Larger than 25 MB', retry: false });
      sent += 1;
    } else {
      small.push(item);
    }
  }
  for (const batch of batches(small)) {
    try {
      const answer = await send(batch);
      added += answer.added;
      undated += answer.undated;
      for (const f of answer.failed) failed.push({ item: batch[f.index], error: f.error, retry: f.retry });
    } catch {
      for (const item of batch) failed.push({ item, error: 'Could not be uploaded', retry: true });
    }
    sent += batch.length;
    show();
  }
  busy = false;
  finish();
}

function finish() {
  const url = `${form.dataset.done}?added=${added}&undated=${undated}`;
  if (!failed.length) {
    location.assign(url);
    return;
  }
  state.textContent = `${plural(added, 'photo')} added. ${plural(failed.length, 'file')} could not be added.`;
  bar.hidden = true;
  list.replaceChildren(...failed.map((f) => {
    const row = document.createElement('li');
    const name = document.createElement('strong');
    name.textContent = f.item.file.name;
    row.append(name, ` ${f.error}`);
    return row;
  }));
  retry.hidden = !failed.some((f) => f.retry);
  see.href = url;
  see.hidden = !added;
  result.hidden = false;
}

form.addEventListener('submit', (e) => {
  e.preventDefault();
  if (busy || !input.files.length) return;
  upload([...input.files].map((file) => ({ file, key: newKey() })));
});

retry.addEventListener('click', () => {
  bar.hidden = false;
  upload(failed.filter((f) => f.retry).map((f) => f.item));
});

window.addEventListener('beforeunload', (e) => {
  if (busy) e.preventDefault();
});
