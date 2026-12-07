// bpmn-engine's harness for the engine survey (../../README.md).
//
//   node run.js <plan.txt> <out.txt>
//
// It reads the plan scripts/engine_survey.py wrote, runs every case on bpmn-engine and
// writes what it observed in the survey's line format. bpmn-engine is taken from the
// differential suite's install (conformance/differential/reference, `npm ci` there).
//
// Scripts and conditions are inline JavaScript that only call next(); bpmn-engine's own
// logic decides all control flow. Timers run in real time: the dialect shortens them to
// 0.2 seconds and the `timer` step sleeps past that.
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { EventEmitter } = require('events');

const reference = path.join(__dirname, '..', '..', '..', 'differential', 'reference');
const resolve = (name) => require.resolve(name, { paths: [reference] });
const { Engine } = require(resolve('bpmn-engine'));
const version = (name) => JSON.parse(fs.readFileSync(path.join(reference, 'node_modules', name, 'package.json'))).version;

class Scripts {
  constructor() { this.compiled = {}; }
  register(element) {
    const { id, behaviour } = element;
    let body, language;
    if (behaviour.scriptFormat) {
      language = behaviour.scriptFormat;
      body = behaviour.script;
    } else if (behaviour.conditionExpression && behaviour.conditionExpression.language) {
      language = behaviour.conditionExpression.language;
      body = behaviour.conditionExpression.body;
    }
    if (language && /^javascript$/i.test(language) && body) {
      this.compiled[id] = new vm.Script(body, { filename: id });
    }
  }
  getScript(_language, element) {
    const script = this.compiled[element.id];
    if (!script) return null;
    return {
      execute(ctx, callback) {
        vm.createContext(ctx);
        ctx.next = callback;
        script.runInContext(ctx);
      },
    };
  }
}

const oneLine = (err) => String((err && err.message) || err).split(/\s+/).join(' ').trim();
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
// The engine runs synchronously up to a wait; a few turns of the event loop later
// everything that no waiting task or timer holds back has happened.
const settle = async () => { for (let i = 0; i < 5; i++) await new Promise((r) => setImmediate(r)); };

function readPlan(file) {
  const cases = [];
  let current = null;
  for (const line of fs.readFileSync(file, 'utf8').split('\n')) {
    const at = line.indexOf(' ');
    const word = at < 0 ? line : line.slice(0, at);
    const rest = at < 0 ? '' : line.slice(at + 1);
    if (word === 'case') {
      const [id, processId, ...model] = rest.split(' ');
      current = { id, processId, model: model.join(' '), watch: [], steps: [] };
    } else if (word === 'watch') current.watch = rest.split(',');
    else if (word === 'step') current.steps.push(rest);
    else if (word === 'endcase') cases.push(current);
    else if (word !== '') throw new Error('plan: unknown directive ' + line);
  }
  return cases;
}

async function runCase(c, out) {
  out.push(`@case ${c.id}`);
  const listener = new EventEmitter();
  const started = {};
  const waiting = {};
  listener.on('activity.start', (api) => { started[api.id] = (started[api.id] || 0) + 1; });
  listener.on('activity.wait', (api) => { waiting[api.id] = api; });
  listener.on('activity.leave', (api) => { delete waiting[api.id]; });

  let engine;
  try {
    engine = Engine({ name: c.id, source: fs.readFileSync(c.model), scripts: new Scripts() });
    await engine.getDefinitions();
  } catch (err) {
    out.push(`@deploy refused ${oneLine(err)}`, '@endcase');
    return;
  }
  out.push('@deploy ok');

  let ended = false;
  let raised = null;
  engine.once('end', () => { ended = true; });
  engine.on('error', (err) => { raised = raised || err; });
  try {
    await engine.execute({ listener, variables: {} });
  } catch (err) {
    raised = raised || err;
  }
  await settle();
  if (raised) {
    out.push(`@start raised ${oneLine(raised)}`, '@endcase');
    return;
  }
  out.push('@start ok');

  for (const step of c.steps) {
    const [verb, arg] = step.split(' ');
    try {
      if (verb === 'observe') {
        const counts = c.watch.map((id) => `${id}=${started[id] || 0}`).join(' ');
        out.push(`@observe ${arg} ended=${ended} incidents=0 ${counts}`);
      } else if (verb === 'complete') {
        const api = waiting[arg];
        if (!api) throw new Error(`task ${arg} is not waiting`);
        api.signal();
        await settle();
      } else if (verb === 'timer') {
        await sleep(800);
        await settle();
      } else {
        throw new Error('unknown step');
      }
      if (raised) throw raised;
    } catch (err) {
      out.push(`@stepfail ${step} :: ${oneLine(err)}`);
      raised = null;
    }
  }
  if (!ended) { try { engine.stop(); } catch (_) { /* a stopped survey case leaves nothing to clean */ } }
  out.push('@endcase');
}

(async () => {
  const [planFile, outFile] = process.argv.slice(2);
  if (!planFile || !outFile) { console.error('usage: node run.js <plan.txt> <out.txt>'); process.exit(2); }
  const out = [`@engine ${version('bpmn-engine')} (bpmn-elements ${version('bpmn-elements')})`, `@runtime Node.js ${process.versions.node}`];
  for (const c of readPlan(planFile)) await runCase(c, out);
  fs.writeFileSync(outFile, out.join('\n') + '\n');
  process.exit(0);
})().catch((err) => { console.error(err); process.exit(1); });
