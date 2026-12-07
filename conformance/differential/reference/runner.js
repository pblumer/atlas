// Reference BPMN engine runner for the Atlas differential oracle.
// Reads a BPMN model (argv[2]), executes it on the independent bpmn-engine, and
// prints {"completed":[activity ids, sorted+unique], "ended":bool} as JSON.
//
// With `--signal <id>` (repeatable) the runner drives a model that waits: when the
// named user task waits and the engine has nothing left to do, it records how often
// each activity has ended so far and then signals the task. The output then also
// carries "waiting" (those counts, null if the task never waited) and "counts" (the
// counts at the end). The join comparison in ../joinrule_test.go reads both.
//
// With `--hold <id>` the runner records the same counts when the named task waits and
// then leaves the task alone, so that a boundary timer on it fires.
//
// Scripts and sequence-flow conditions are inline JavaScript, evaluated in a vm
// sandbox: they only compute values. bpmn-engine's own logic decides all control
// flow (gateway routing, joins, branch selection) — that independence is the point.
const { Engine } = require('bpmn-engine');
const { EventEmitter } = require('events');
const fs = require('fs');
const vm = require('vm');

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

const modelPath = process.argv[2];
const usage = 'usage: node runner.js <model.bpmn> [--signal <id> | --hold <id>]...';
if (!modelPath) { console.error(usage); process.exit(2); }

const signals = new Set();
const holds = new Set();
for (let i = 3; i < process.argv.length; i++) {
  const flag = process.argv[i];
  if ((flag !== '--signal' && flag !== '--hold') || !process.argv[i + 1]) {
    console.error(usage); process.exit(2);
  }
  (flag === '--signal' ? signals : holds).add(process.argv[++i]);
}

const listener = new EventEmitter();
const completed = [];
listener.on('activity.end', (api) => completed.push(api.id));

const engine = Engine({ name: 'reference', source: fs.readFileSync(modelPath), scripts: new Scripts() });

function fail(err) { console.error('reference error:', err && err.message); process.exit(1); }

if (signals.size === 0 && holds.size === 0) {
  engine.execute({ listener, variables: {} })
    .then(() => {
      const unique = [...new Set(completed)].sort();
      process.stdout.write(JSON.stringify({ completed: unique, ended: engine.state === 'idle' }));
    })
    .catch(fail);
} else {
  const tally = () => {
    const counts = {};
    for (const id of completed) counts[id] = (counts[id] || 0) + 1;
    return counts;
  };
  let waiting = null;
  let ended = false;
  let printed = false;
  const print = () => {
    if (printed) return;
    printed = true;
    const unique = [...new Set(completed)].sort();
    process.stdout.write(JSON.stringify({ completed: unique, ended, waiting, counts: tally() }));
  };
  // The engine runs synchronously up to a wait, so by the next turn of the event
  // loop everything the waiting task does not hold back has happened: that is the
  // state the snapshot records before the task is signalled.
  listener.on('activity.wait', (api) => {
    if (!signals.has(api.id) && !holds.has(api.id)) return;
    setImmediate(() => {
      if (waiting === null) waiting = tally();
      if (signals.has(api.id)) api.signal();
    });
  });
  engine.once('end', () => { ended = true; });
  // A model that stops without ending leaves the event loop empty: report it as
  // not ended instead of exiting without output.
  process.on('beforeExit', print);
  engine.execute({ listener, variables: {} }).catch(fail);
}
