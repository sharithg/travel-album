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
const skippedList = result.querySelector('.skipped');
const dupes = result.querySelector('.dupes');

const batchFiles = 10;
const batchBytes = 30 * 1024 * 1024;
const maxFile = Number(form.dataset.maxFile);

let failed = [];
let added = 0;
let undated = 0;
let improved = 0;
let skipped = [];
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

async function send(batch, anyway = false, more = false) {
  const body = new FormData();
  if (anyway) body.append('anyway', '1');
  // The album sorts the photos onto the timeline once, after the last batch.
  if (more) body.append('more', '1');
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
  const all = batches(small);
  for (const [n, batch] of all.entries()) {
    try {
      const answer = await send(batch, false, n < all.length - 1);
      added += answer.added;
      undated += answer.undated;
      improved += answer.improved;
      for (const s of answer.skipped) skipped.push({ item: batch[s.index], why: s.why, match: s.match });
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

// A skipped file is still here, so it can be sent again, to be added whatever
// it matches. The new key makes it a new upload.
async function addAnyway(entry, button) {
  if (busy) return;
  busy = true;
  button.disabled = true;
  entry.item.key = entry.forced ??= newKey();
  try {
    const answer = await send([entry.item], true);
    if (answer.failed.length) throw new Error(answer.failed[0].error);
    added += answer.added;
    undated += answer.undated;
    skipped = skipped.filter((s) => s !== entry);
    busy = false;
    finish(true);
  } catch {
    busy = false;
    button.disabled = false;
    button.textContent = 'Could not be added; try again';
  }
}

function skippedRow(entry) {
  const row = document.createElement('li');
  if (entry.match) {
    const img = document.createElement('img');
    img.src = entry.match;
    img.alt = 'The photo it matched';
    row.append(img);
  }
  const text = document.createElement('span');
  const name = document.createElement('strong');
  name.textContent = entry.item.file.name;
  text.append(name, ` ${entry.why}`);
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'anyway';
  button.textContent = 'Add anyway';
  button.setAttribute('aria-label', `Add anyway: ${entry.item.file.name}`);
  button.addEventListener('click', () => addAnyway(entry, button));
  row.append(text, button);
  return row;
}

// stay keeps the results on screen even with nothing left to report.
function finish(stay = false) {
  const url = `${form.dataset.done}?added=${added}&undated=${undated}&skipped=${skipped.length}&improved=${improved}`;
  if (!failed.length && !skipped.length && !stay) {
    location.assign(url);
    return;
  }
  const said = [`${plural(added, 'photo')} added.`];
  if (improved) said.push(`${improved} replaced a poorer copy.`);
  if (skipped.length) said.push(`${plural(skipped.length, 'file')} skipped.`);
  if (failed.length) said.push(`${plural(failed.length, 'file')} could not be added.`);
  state.textContent = said.join(' ');
  bar.hidden = true;
  skippedList.replaceChildren(...skipped.map(skippedRow));
  skippedList.hidden = !skipped.length;
  dupes.hidden = !skipped.length && !improved;
  list.replaceChildren(...failed.map((f) => {
    const row = document.createElement('li');
    const name = document.createElement('strong');
    name.textContent = f.item.file.name;
    row.append(name, ` ${f.error}`);
    return row;
  }));
  retry.hidden = !failed.some((f) => f.retry);
  see.href = url;
  see.hidden = false;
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
