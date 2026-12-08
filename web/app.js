const field = (id) => document.getElementById(id);
const form = field('scenario');
const selector = field('case');
const status = field('status');
const report = field('report');
const pipeline = field('pipeline');
const run = form.querySelector('button[type="submit"]');
const formats = new Intl.NumberFormat('en');
const labels = { built: 'Built', reused: 'Cache hit', repaired: 'Repaired' };
const explanation = {
  cold: 'This run starts with an empty cache.',
  warm: 'The same graph and inputs ran again.',
  edit: 'One input changed. Tasks with unaffected inputs can keep their previous outputs.',
  corrupt: 'One cached output was altered. The rebuilt bytes matched the previous digest.',
};
let steps = [];
let selected = '';

function make(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

function badge(state) {
  return make('span', labels[state], state === 'reused' ? 'state hit' : 'state ' + state);
}

function showTask(id) {
  const task = steps.find(({ id: name }) => name === id);
  if (!task) return;
  selected = id;
  for (const button of pipeline.querySelectorAll('button')) {
    button.setAttribute('aria-pressed', String(button.dataset.id === id));
  }
  const fields = make('dl');
  const details = {
    Operation: task.op,
    Dependencies: task.needs?.join(', ') || 'None',
    'Cache key': task.key,
    'Output SHA-256': task.digest,
    'Output size': formats.format(task.outputBytes) + ' bytes',
    'Output preview': task.preview || 'Empty output',
  };
  for (const [label, value] of Object.entries(details)) {
    fields.append(make('dt', label), make('dd', value));
  }
  field('task-details').replaceChildren(make('h3', id), badge(task.status), fields);
}

function counts(built, reused, repaired) {
  field('counts').replaceChildren(...Object.entries({ Built: built, 'Cache hits': reused, Repaired: repaired })
    .map(([label, value]) => {
      const card = make('article');
      card.append(make('span', label), make('strong', formats.format(value)));
      return card;
    }));
}

function render(result) {
  steps = result.steps;
  counts(result.built, result.reused, result.repaired);
  const layers = new Map();
  const depths = new Map();
  for (const step of steps) {
    const depth = Math.max(0, ...(step.needs ?? []).map((dep) => (depths.get(dep) ?? 0) + 1));
    depths.set(step.id, depth);
    if (!layers.has(depth)) layers.set(depth, []);
    layers.get(depth).push(step);
  }
  pipeline.replaceChildren(...Array.from(layers).sort(([a], [b]) => a - b).map(([depth, tasks]) => {
    const stage = make('section', undefined, 'stage');
    stage.append(make('h3', depth === 0 ? 'Source tasks' : 'Depth ' + depth));
    const list = make('ul');
    for (const task of tasks) {
      const item = make('li');
      const button = make('button', undefined, 'task');
      button.type = 'button';
      button.dataset.id = task.id;
      button.append(make('strong', task.id), make('small', task.needs?.join(' + ') || task.op), badge(task.status));
      button.addEventListener('click', () => showTask(task.id));
      item.append(button);
      list.append(item);
    }
    stage.append(list);
    return stage;
  }));
  const pick = steps.find((task) => task.status === 'repaired') || steps.find((task) => task.id === selected) || steps[0];
  if (pick) showTask(pick.id);
  report.hidden = false;
}

async function replay() {
  const scenario = selector.value;
  run.disabled = selector.disabled = true;
  report.setAttribute('aria-busy', 'true');
  status.textContent = 'Running the build graph…';
  status.dataset.error = 'false';
  try {
    const response = await fetch('/api/demo?scenario=' + encodeURIComponent(scenario));
    const result = await response.json();
    if (!response.ok) throw new Error(result.error || 'The build service rejected this scenario.');
    render(result);
    status.textContent = explanation[result.scenario];
  } catch (failure) {
    status.dataset.error = 'true';
    status.textContent = failure.message + (report.hidden ? '' : ' Showing the previous run.');
  } finally {
    report.setAttribute('aria-busy', 'false');
    run.disabled = selector.disabled = false;
  }
}

form.addEventListener('submit', (event) => {
  event.preventDefault();
  replay();
});
replay();
