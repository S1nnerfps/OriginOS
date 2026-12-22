const screen = document.querySelector('#screen');
const connection = document.querySelector('#connection');
const draft = document.querySelector('#draft');
const title = document.querySelector('#draft-title');
const fields = document.querySelector('#fields');
const buttons = document.querySelector('#actions');
const output = document.querySelector('#result');
let previousFrame;
let revision;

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

function drawWindow(spec) {
  draft.hidden = !spec;
  if (!spec) {
    revision = undefined;
    return;
  }
  title.textContent = spec.title;
  draft.dataset.theme = spec.theme;
  if (revision === spec.revision) return;
  revision = spec.revision;
  fields.replaceChildren();
  buttons.replaceChildren();
  output.textContent = '';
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
      button.disabled = true;
      const values = Object.fromEntries([...inputs].map(([id, input]) => [id, input.value]));
      try {
        const response = await fetch('calculate', {
          method: 'POST',
          headers: {'Content-Type': 'application/json'},
          body: JSON.stringify({revision: spec.revision, action: index, values}),
        });
        const answer = await response.json();
        if (spec.revision === revision) output.textContent = answer.result ?? answer.error;
      } catch {
        if (spec.revision === revision) output.textContent = '无法连接当前 OriginOS 会话。';
      } finally {
        button.disabled = false;
      }
    });
    buttons.append(button);
  }
}

async function updateWindow() {
  try {
    const response = await fetch('draft.json');
    if (response.ok) drawWindow(await response.json());
  } catch {
    // Keep the current draft visible during a temporary connection failure.
  } finally {
    setTimeout(updateWindow, 450);
  }
}

updateFrame();
updateWindow();
