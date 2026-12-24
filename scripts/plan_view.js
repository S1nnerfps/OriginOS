// The terminal remains the only place to authorize or execute a plan.
(() => {
  const panel = document.querySelector('#plan');
  const phase = panel.querySelector('#plan-phase');
  const colors = {pending:'#7597aa', running:'#81c5ff', complete:'#68e2bd',
    stopped:'#ff9988', skipped:'#91a6ba', cancelled:'#dbbc87'};
  const names = {pending:'等待', running:'执行中', complete:'完成', stopped:'停止',
    skipped:'跳过', cancelled:'已取消'};
  const stages = {open:'文件打开失败', read:'读取失败', output:'输出失败', limit:'内容被截断',
    close:'关闭失败', validate:'校验失败', fork:'派发失败', wait:'等待失败', exit:'程序异常退出'};
  function add(parent, tag, cls, text) {
    const child = document.createElement(tag);
    child.className = cls;
    child.textContent = text;
    parent.append(child);
    return child;
  }
  function render(plan) {
    panel.hidden = !plan;
    if (!plan) return;
    const list = panel.querySelector('ol');
    const bars = panel.querySelector('.meters');
    list.replaceChildren();
    bars.replaceChildren();
    const rows = plan.steps;
    const count = rows.filter(s => s.state === 'complete').length;
    const outcome = rows.some(s => s.state === 'stopped') ? '中途停止' :
      rows.some(s => s.state === 'cancelled') ? '已取消' : count === rows.length ? '全部完成' : '记录不完整';
    phase.textContent = plan.phase === 'rejected' ? '计划未通过检查' :
      (plan.recovery ? '恢复计划 ' : '计划 ') + plan.id + '　' + ({preview:'待确认',running:'执行中',ended:outcome})[plan.phase];
    for (const [index,s] of rows.entries()) {
      const row = add(list, 'li', '', '');
      row.style.setProperty('--tone', colors[s.state]);
      add(bars, 'span', '', '').style.background = colors[s.state];
      add(row, 'span', 'index', index + 1);
      const head = add(row, 'div', 'plan-row', '');
      const launch = s.op === 'demo.list';
      add(head, 'strong', '', launch ? '列出演示目录' : '读取文件');
      add(head, 'span', 'state', s.retained ? '已保留' : names[s.state]);
      const group = rows.filter(item => !item.retained && item.after === s.after).length === 2;
      const dep = s.after ? '等待前 ' + s.after + ' 步成功' : '起始组';
      const worker = s.retained ? '沿用上次结果' : s.pid ? '并发 PID ' + s.pid : s.serial ? '串行回退' : group ? '可并发' : '顺序执行';
      add(row, 'small', '', [dep, worker, launch ? '/bin/ls' : 'Huginn'].join('　·　'));
      let info = '';
      if (s.denied) info = '内核拒绝派发';
      else if (s.state === 'stopped') info = stages[s.stage] || '操作失败';
      else if (s.state === 'skipped') info = '前置步骤未完成';
      else if (s.state === 'complete' && launch) info = '已准入并退出';
      if (s.bytes !== undefined) info += '　读取 ' + s.bytes + ' 字节';
      if (s.limit !== undefined)
        info += '　上限 ' + s.limit + ' 页 · 估算 ' + s.estimate + ' 页 · 同类历史峰值 ' + s.peak + ' 页';
      else if (launch && s.state === 'pending')
        info += '页预算　' + (s.budget === 'auto' ? '自动' : s.budget + ' 页');
      if (s.retained) info = '本次未重复执行';
      if (info) add(row, 'small', 'metrics', info.trim());
    }
    panel.querySelector('footer').textContent = plan.phase === 'rejected' ? '未执行任何步骤，请在终端检查命令。' :
      plan.phase === 'preview' ? '请在 Huginn 终端输入 yes 确认，或输入 no 取消。' :
      outcome === '中途停止' && plan.phase === 'ended' ? '输入 $s plan retry 重试，或用 $s plan fix N /demo/PATH 修正失败的读取步骤。' :
      '完成 ' + count + ' / ' + rows.length + ' 步　·　输入 $s plan 查看终端记录';
  }
  let previous;
  async function poll() {
    try {
      const reply = await fetch('plan.json', {cache:'no-store', signal:AbortSignal.timeout(2500)});
      if (!reply.ok) throw Error();
      const raw = await reply.text();
      if (raw !== previous) {
        render(JSON.parse(raw));
        previous = raw;
      }
    } catch {
      previous = undefined;
      phase.textContent = '连接中断 · 暂停更新';
      panel.querySelector('footer').textContent = '上方保留最后一次收到的记录。';
    } finally {
      setTimeout(poll, document.hidden ? 1500 : 350);
    }
  }
  poll();
})();
