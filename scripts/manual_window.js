const screen = document.querySelector('#screen');
const connection = document.querySelector('#connection');
const draft = document.querySelector('#draft');
const title = document.querySelector('#draft-title');
const fields = document.querySelector('#fields');
const buttons = document.querySelector('#actions');
const output = document.querySelector('#result');
let previousFrame;
const warning = document.querySelector('#window-warning');
let revision = 0;
let layout;
const clock = document.querySelector('#clock');
const caption = clock.querySelector('small');
const normalCaption = caption.textContent;
let tick;
let receiptFrame;
let clockRun;

function stopClock() {
  clearTimeout(tick);
  cancelAnimationFrame(receiptFrame);
  clockRun = undefined;
}

// Report only a visible change to this session's local display service.
// Never submit the title, wall time, user inputs or screenshots.
function reportTick(version, second) {
  cancelAnimationFrame(receiptFrame);
  const run = clockRun;
  receiptFrame = requestAnimationFrame(async () => {
    if (run !== clockRun || document.hidden || clock.hidden || version !== revision ||
        !clock.getClientRects().length ||
        clock.querySelector('#second').getAttribute('transform') !== 'rotate(' + second * 6 + ')' ||
        clock.querySelector('time').textContent.slice(-2) !== String(second).padStart(2, '0')) return;
    try {
      const response = await fetch('tick', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({revision: version, second}),
        signal: AbortSignal.timeout(1500),
      });
      if (!response.ok) throw new Error();
      if (run === clockRun) caption.textContent = normalCaption;
    } catch {
      if (run === clockRun) caption.textContent = '浏览器本地时间 · 无法向终端回传走时记录';
    }
  });
}

function showClock(spec, version) {
  const ticks = clock.querySelector('#ticks');
  if (!ticks.childElementCount) {
    for (let i = 0; i < 60; i++) {
      const mark = document.createElementNS('http://www.w3.org/2000/svg', 'line');
      mark.setAttribute('transform', 'rotate(' + i * 6 + ')');
      mark.setAttribute('y1', '-101');
      mark.setAttribute('y2', i % 5 ? '-98' : '-91');
      mark.setAttribute('stroke-width', i % 5 ? '1' : '2');
      ticks.append(mark);
    }
  }
  clock.hidden = false;
  clockRun = {};
  caption.textContent = normalCaption;
  draft.dataset.clock = spec.face;
  function update() {
    // Read wall time afresh after background throttling or a local time change.
    const now = new Date();
    const s = now.getSeconds();
    const m = now.getMinutes() + s / 60;
    const h = now.getHours() % 12 + m / 60;
    for (const [id, degrees] of [['hour', h * 30], ['minute', m * 6], ['second', s * 6]]) {
      clock.querySelector('#' + id).setAttribute('transform', 'rotate(' + degrees + ')');
    }
    clock.querySelector('time').textContent = now.toTimeString().slice(0, 8);
    if (!document.hidden) reportTick(version, s);
    tick = setTimeout(update, spec.tick_ms - now.getMilliseconds());
  }
  update();
}

async function updateFrame() {
  try {
    const frame = await fetch('frame.png');
    if (frame.status === 204) {
      screen.closest('figure').hidden = true;
      return;
    }
    if (!frame.ok) throw new Error('QEMU unavailable');
    const next = URL.createObjectURL(await frame.blob());
    screen.src = next;
    screen.hidden = false;
    connection.hidden = true;
    if (previousFrame) URL.revokeObjectURL(previousFrame);
    previousFrame = next;
  } catch {
    connection.textContent = '等待 QEMU 画面。若已关机，可以关闭此页面。';
    screen.hidden = true;
    connection.hidden = false;
  }
  setTimeout(updateFrame, 350);
}

// Check the whole replacement before touching the last usable window. Go
// emits null inputs for a constant formula, and [] for the built-in clock.
function checkWindow(spec) {
  if (spec === null) return;
  if (!Number.isSafeInteger(spec.revision) || spec.revision < 1 ||
      typeof spec.title !== 'string' || !spec.title.trim()) return '窗口描述不完整。';
  if (spec.revision < revision || (spec.revision === revision && draft.hidden)) {
    return '收到已失效的旧窗口。';
  }
  if ('clock' in spec) {
    if (spec.clock?.source !== 'browser-local' || spec.clock.face !== 'analog-digital' ||
        spec.clock.tick_ms !== 1000 || Object.keys(spec.clock).length !== 3 ||
        !Array.isArray(spec.inputs) || spec.inputs.length ||
        !Array.isArray(spec.actions) || spec.actions.length) {
      return '当前窗口缺少受支持的时间源、表盘或自动刷新方式，时钟也不能附带公式。';
    }
  } else {
    const inputs = spec.inputs === null ? [] : spec.inputs;
    const actions = spec.actions;
    const labeled = item => typeof item?.label === 'string' && item.label.trim();
    if (!Array.isArray(inputs) || inputs.length > 6 ||
        !inputs.every(f => labeled(f) && typeof f.id === 'string' && /^[a-z][a-z0-9_]{0,11}$/.test(f.id) &&
          typeof f.default === 'string') || new Set(inputs.map(f => f.id)).size !== inputs.length ||
        !Array.isArray(actions) || !actions.length || actions.length > 12 ||
        !actions.every(a => labeled(a) && typeof a.formula === 'string' && a.formula.trim())) {
      return '窗口的输入框或公式按钮不完整。';
    }
  }
}

function pauseWindow(reason) {
  stopClock();
  if (!clock.hidden) caption.textContent = '已暂停 · 仅显示最后一次读数';
  buttons.inert = true;
  const message = reason + (draft.hidden ? '' : ' 已保留上次画面。') + ' 正在重试。';
  if (warning.textContent !== message) warning.textContent = message;
  warning.hidden = false;
}

function drawWindow(spec) {
  const reason = checkWindow(spec);
  if (reason) return pauseWindow(reason);
  // Only the title may change without a new revision.
  const next = spec && JSON.stringify([spec.theme, spec.clock, spec.inputs, spec.actions]);
  if (spec && spec.revision === revision && next !== layout) {
    return pauseWindow('同一版本的窗口内容发生冲突。');
  }
  warning.hidden = true;
  buttons.inert = false;
  if (spec) {
    title.textContent = spec.title;
    if (revision === spec.revision) {
      if (spec.clock && !clockRun) showClock(spec.clock, revision);
      return;
    }
  } else if (draft.hidden) return;
  stopClock();
  draft.hidden = !spec;
  clock.hidden = true;
  delete draft.dataset.clock;
  layout = next;
  fields.replaceChildren();
  buttons.replaceChildren();
  output.textContent = '';
  if (!spec) return;
  revision = spec.revision;
  draft.dataset.theme = spec.theme;
  if (spec.clock) {
    showClock(spec.clock, spec.revision);
    return;
  }
  const inputs = new Map();
  for (const field of spec.inputs || []) {
    const label = document.createElement('label');
    const input = document.createElement('input');
    label.textContent = field.label;
    input.value = field.default;
    input.maxLength = 96;
    label.append(input);
    fields.append(label);
    inputs.set(field.id, input);
  }
  for (const [index, action] of spec.actions.entries()) {
    const button = document.createElement('button');
    button.type = 'button';
    button.textContent = action.label;
    button.addEventListener('click', async () => {
      if (buttons.inert || !button.isConnected) return;
      button.disabled = true;
      const values = Object.fromEntries([...inputs].map(([id, input]) => [id, input.value]));
      try {
        const response = await fetch('calculate', {
          method: 'POST',
          headers: {'Content-Type': 'application/json'},
          body: JSON.stringify({revision: spec.revision, action: index, values}),
          signal: AbortSignal.timeout(3000),
        });
        const answer = await response.json();
        if (button.isConnected && !buttons.inert) output.textContent = answer.result ?? answer.error;
      } catch {
        if (button.isConnected && !buttons.inert) output.textContent = '无法连接当前 OriginOS 会话。';
      } finally {
        button.disabled = false;
      }
    });
    buttons.append(button);
  }
}

async function updateWindow() {
  try {
    const response = await fetch('draft.json', {signal: AbortSignal.timeout(2000)});
    if (!response.ok) throw new Error();
    drawWindow(await response.json());
  } catch (error) {
    pauseWindow(error instanceof SyntaxError ? '无法解析窗口描述。' : '无法连接 OriginOS 窗口服务。');
  } finally {
    setTimeout(updateWindow, 450);
  }
}

updateFrame();
updateWindow();
