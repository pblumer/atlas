#!/usr/bin/env python3
"""Engine survey: what several BPMN engines do on the same models, against the text.

The survey is run by hand, from time to time. It is not a CI gate and pins no engine's
behaviour. Its parts:

  conformance/survey/cases.json     the cases: model, steps, the clause and the expectation
  conformance/survey/models/        the models, in a neutral subset of BPMN
  conformance/survey/harness/       one harness per engine
  conformance/survey/results/       what each engine did when it was last measured (dated)
  conformance/survey/reach.json     which register rows the method can reach, and what the others need
  conformance/survey/clauses.json   the sentences of the specification the rows rest on (survey_clauses.py)
  conformance/survey/ENGINE_COMPARISON.md   the report, generated from the above
  conformance/survey/CLAUSE_SENTENCES.md    the sentences per row and which a case tests, generated

Commands:

  engine_survey.py                      regenerate the reports from the stored results
  engine_survey.py --check              fail if cases are invalid or a report is stale
  engine_survey.py --run ENGINE...      measure the engines named (or "all") and store results
  engine_survey.py --dialect ENGINE DIR write the engine's models and plan to DIR, run nothing
  engine_survey.py --spec-text TEXT     check the listed sentences and the cases' quotes against a
                                        text extraction of the specification (pdftotext -layout)
  engine_survey.py --spec-listing TEXT  print every listed sentence in full from that text

Only --run needs the engines, and only the --spec options need the specification's text, which is
not in the repository. Everything else is offline. See conformance/survey/README.md.
"""

from __future__ import annotations

import argparse
import datetime
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
from pathlib import Path

import survey_clauses

ROOT = Path(__file__).resolve().parent.parent
SURVEY = ROOT / "conformance" / "survey"
CASES = SURVEY / "cases.json"
MODELS = SURVEY / "models"
HARNESS = SURVEY / "harness"
RESULTS = SURVEY / "results"
REPORT = SURVEY / "ENGINE_COMPARISON.md"
REACH = SURVEY / "reach.json"
REGISTRY = ROOT / "conformance" / "registry" / "registry.json"

BPMN = "http://www.omg.org/spec/BPMN/20100524/MODEL"
XSI = "http://www.w3.org/2001/XMLSchema-instance"
ZEEBE = "http://camunda.org/schema/zeebe/1.0"

# The engines of the survey, in report order. "kind" selects how the harness is started.
ENGINES = {
    "atlas": {"label": "atlas", "product": "atlas (this repository)", "kind": "go"},
    "bpmn-engine": {"label": "bpmn-engine", "product": "bpmn-engine (paed01)", "kind": "node"},
    "camunda7": {"label": "Camunda 7", "product": "Camunda 7 (camunda-engine)", "kind": "maven"},
    "zeebe": {"label": "Zeebe", "product": "Zeebe (zeebe-process-test-engine)", "kind": "maven"},
    "flowable": {"label": "Flowable", "product": "Flowable (flowable-engine)", "kind": "maven"},
    "jbpm": {"label": "jBPM", "product": "jBPM 7 (jbpm-bpmn2)", "kind": "maven"},
}

# Engines without a clock the harness can move run timers in real time; their dialect
# shortens every timer to this duration and the harness sleeps past it.
REAL_TIME_TIMER = {"bpmn-engine": "PT0.2S", "jbpm": "PT1S"}

BASES = ("text", "reading", "none")
VERDICTS = ("conforms", "deviates", "refused", "observed", "no result", "not measured")

# The neutral subset. A model that uses anything else is refused, so that a case never
# rests on an element no dialect was written for.
NEUTRAL_NODES = {"startEvent", "endEvent", "task", "userTask", "exclusiveGateway", "inclusiveGateway",
                 "parallelGateway", "boundaryEvent"}
WATCHABLE = {"task", "userTask", "endEvent"}
STEP = re.compile(r"^(observe [A-Za-z][A-Za-z0-9-]*|complete [A-Za-z][A-Za-z0-9_]*|timer)$")


class SurveyError(Exception):
    pass


# --------------------------------------------------------------------------- neutral models


def _tag(el):
    return el.tag.split("}", 1)[1] if el.tag.startswith("{") else el.tag


class Neutral:
    """A parsed neutral model: its process id, nodes and flows."""

    def __init__(self, name: str, text: str):
        self.name = name
        try:
            root = ET.fromstring(text)
        except ET.ParseError as exc:
            raise SurveyError(f"model {name}: not well-formed: {exc}") from exc
        if root.tag != f"{{{BPMN}}}definitions":
            raise SurveyError(f"model {name}: root is not a BPMN definitions element")
        processes = [c for c in root if _tag(c) == "process"]
        if len(root) != 1 or len(processes) != 1:
            raise SurveyError(f"model {name}: exactly one process and nothing else is allowed")
        proc = processes[0]
        self.process_id = proc.get("id", "")
        if not re.fullmatch(r"[A-Za-z][A-Za-z0-9]*", self.process_id):
            raise SurveyError(f"model {name}: process id must be letters and digits")
        self.nodes: list[dict] = []
        self.flows: list[dict] = []
        ids = set()
        for el in proc:
            kind = _tag(el)
            ident = el.get("id", "")
            if not re.fullmatch(r"[A-Za-z][A-Za-z0-9_]*", ident) or ident in ids:
                raise SurveyError(f"model {name}: missing, malformed or repeated id {ident!r}")
            ids.add(ident)
            if kind == "sequenceFlow":
                self.flows.append(self._flow(el, ident))
            elif kind in NEUTRAL_NODES:
                self.nodes.append(self._node(el, kind, ident))
            else:
                raise SurveyError(f"model {name}: element {kind} is outside the neutral subset")
        node_ids = {n["id"] for n in self.nodes}
        flow_ids = {f["id"] for f in self.flows}
        for f in self.flows:
            if f["source"] not in node_ids or f["target"] not in node_ids:
                raise SurveyError(f"model {name}: flow {f['id']} joins unknown nodes")
        for n in self.nodes:
            if n.get("default") and n["default"] not in flow_ids:
                raise SurveyError(f"model {name}: default flow of {n['id']} is unknown")
            if n["kind"] == "boundaryEvent" and self.kind_of(n["attachedTo"]) != "userTask":
                raise SurveyError(f"model {name}: boundary event {n['id']} must sit on a userTask")
        # The text allows a process level without a start event and without an end event,
        # and forbids one of them without the other (clause 10.5.2, p. 238: "If there is an
        # End Event, then there MUST be at least one Start Event"; clause 10.5.3, p. 246:
        # "If there is a Start Event, then there MUST be at least one End Event"). A model
        # that breaks this is one the text gives no behaviour for, so no case may rest on it.
        kinds = {n["kind"] for n in self.nodes}
        if ("startEvent" in kinds) != ("endEvent" in kinds):
            raise SurveyError(f"model {name}: a start event without an end event, or the reverse, "
                              "is forbidden by clauses 10.5.2 and 10.5.3; use both or neither")

    def _flow(self, el, ident):
        cond = None
        for child in el:
            if _tag(child) != "conditionExpression" or len(child) or child.attrib:
                raise SurveyError(f"model {self.name}: flow {ident} has content outside the neutral subset")
            cond = (child.text or "").strip()
            if cond not in ("true", "false"):
                raise SurveyError(f"model {self.name}: condition of {ident} must be true or false")
        extra = set(el.attrib) - {"id", "sourceRef", "targetRef"}
        if extra:
            raise SurveyError(f"model {self.name}: flow {ident} has attributes {sorted(extra)}")
        return {"id": ident, "source": el.get("sourceRef"), "target": el.get("targetRef"), "condition": cond}

    def _node(self, el, kind, ident):
        node = {"id": ident, "kind": kind}
        allowed = {"id"}
        if kind.endswith("Gateway"):
            allowed.add("default")
            node["default"] = el.get("default")
        if kind == "boundaryEvent":
            allowed |= {"attachedToRef", "cancelActivity"}
            node["attachedTo"] = el.get("attachedToRef")
            if el.get("cancelActivity") not in ("true", "false"):
                raise SurveyError(f"model {self.name}: boundary event {ident} must state cancelActivity")
            node["interrupting"] = el.get("cancelActivity") == "true"
            dur = el.find(f"{{{BPMN}}}timerEventDefinition/{{{BPMN}}}timeDuration")
            if len(el) != 1 or dur is None or not re.fullmatch(r"PT\d+S", (dur.text or "").strip()):
                raise SurveyError(f"model {self.name}: boundary event {ident} must be a timer with a PTnS duration")
            node["duration"] = dur.text.strip()
        elif len(el):
            raise SurveyError(f"model {self.name}: node {ident} has content outside the neutral subset")
        extra = set(el.attrib) - allowed
        if extra:
            raise SurveyError(f"model {self.name}: node {ident} has attributes {sorted(extra)}")
        return node

    def kind_of(self, ident):
        for n in self.nodes:
            if n["id"] == ident:
                return n["kind"]
        return None

    def degree(self, ident):
        return (sum(1 for f in self.flows if f["target"] == ident), sum(1 for f in self.flows if f["source"] == ident))


def load_neutral(name: str) -> Neutral:
    path = MODELS / f"{name}.bpmn"
    if not path.is_file():
        raise SurveyError(f"model {name}: {path.relative_to(ROOT)} does not exist")
    return Neutral(name, path.read_text(encoding="utf-8"))


# --------------------------------------------------------------------------- dialects

ET.register_namespace("", BPMN)
ET.register_namespace("xsi", XSI)
ET.register_namespace("zeebe", ZEEBE)


def _q(name):
    return f"{{{BPMN}}}{name}"


def _formal(parent, name, text, language=None):
    el = ET.SubElement(parent, _q(name))
    el.set(f"{{{XSI}}}type", "tFormalExpression")
    if language:
        el.set("language", language)
    el.text = text
    return el


def _auto_task(proc, engine, ident):
    """A task that runs without anybody doing anything."""
    if engine == "atlas":
        el = ET.SubElement(proc, _q("scriptTask"), {"id": ident})
        ext = ET.SubElement(el, _q("extensionElements"))
        ET.SubElement(ext, f"{{{ZEEBE}}}script", {"expression": "= 1", "resultVariable": ident})
    elif engine == "bpmn-engine":
        el = ET.SubElement(proc, _q("scriptTask"), {"id": ident, "scriptFormat": "javascript"})
        ET.SubElement(el, _q("script")).text = "next();"
    elif engine == "jbpm":
        el = ET.SubElement(proc, _q("scriptTask"), {"id": ident, "name": ident, "scriptFormat": "http://www.java.com/java"})
        ET.SubElement(el, _q("script")).text = ";"
    else:
        ET.SubElement(proc, _q("task"), {"id": ident})


def _wait_task(proc, engine, ident):
    """A task that waits until the harness completes it."""
    if engine in ("atlas", "zeebe"):
        el = ET.SubElement(proc, _q("serviceTask"), {"id": ident})
        ext = ET.SubElement(el, _q("extensionElements"))
        ET.SubElement(ext, f"{{{ZEEBE}}}taskDefinition", {"type": ident})
    elif engine == "jbpm":
        ET.SubElement(proc, _q("userTask"), {"id": ident, "name": ident})
    else:
        ET.SubElement(proc, _q("userTask"), {"id": ident})


def _condition(flow, engine, value):
    if engine == "atlas":
        ET.SubElement(flow, _q("conditionExpression")).text = f"= {value}"
    elif engine == "zeebe":
        _formal(flow, "conditionExpression", f"={value}")
    elif engine == "bpmn-engine":
        _formal(flow, "conditionExpression", f"next(null, {value});", "javascript")
    elif engine == "jbpm":
        _formal(flow, "conditionExpression", f"return {value};", "http://www.java.com/java")
    else:  # camunda7, flowable: JUEL
        _formal(flow, "conditionExpression", "${" + value + "}")


def dialect(engine: str, neutral: Neutral) -> str:
    """The neutral model in the engine's dialect. Ids, nodes, flows and conditions are
    kept one for one: a dialect names how a thing is written, it never adds or drops one."""
    if engine not in ENGINES:
        raise SurveyError(f"unknown engine {engine}")
    root = ET.Element(_q("definitions"), {"id": f"d_{neutral.process_id}", "targetNamespace": "http://atlas/conformance/survey"})
    proc = ET.SubElement(root, _q("process"), {"id": neutral.process_id, "isExecutable": "true"})
    if engine == "jbpm":
        proc.set("name", neutral.process_id)
    for n in neutral.nodes:
        kind, ident = n["kind"], n["id"]
        if kind == "task":
            _auto_task(proc, engine, ident)
        elif kind == "userTask":
            _wait_task(proc, engine, ident)
        elif kind == "boundaryEvent":
            el = ET.SubElement(proc, _q("boundaryEvent"), {
                "id": ident, "attachedToRef": n["attachedTo"], "cancelActivity": "true" if n["interrupting"] else "false"})
            timer = ET.SubElement(el, _q("timerEventDefinition"))
            _formal(timer, "timeDuration", REAL_TIME_TIMER.get(engine, n["duration"]))
        elif kind.endswith("Gateway"):
            attrs = {"id": ident}
            if n.get("default"):
                attrs["default"] = n["default"]
            if engine == "jbpm":
                incoming, outgoing = neutral.degree(ident)
                if incoming > 1 and outgoing > 1:
                    raise SurveyError(f"model {neutral.name}: jBPM has no dialect for the mixed gateway {ident}")
                attrs["gatewayDirection"] = "Converging" if incoming > 1 else "Diverging"
            ET.SubElement(proc, _q(kind), attrs)
        else:
            ET.SubElement(proc, _q(kind), {"id": ident})
    for f in neutral.flows:
        el = ET.SubElement(proc, _q("sequenceFlow"), {"id": f["id"], "sourceRef": f["source"], "targetRef": f["target"]})
        if f["condition"] is not None:
            _condition(el, engine, f["condition"])
    ET.indent(root, space="  ")
    return '<?xml version="1.0" encoding="UTF-8"?>\n' + ET.tostring(root, encoding="unicode") + "\n"


# --------------------------------------------------------------------------- cases


def load_cases() -> dict:
    return json.loads(CASES.read_text(encoding="utf-8"))


def registry_rows() -> list[dict]:
    return json.loads(REGISTRY.read_text(encoding="utf-8"))["requirements"]


def observe_labels(case: dict) -> list[str]:
    return [s.split(" ", 1)[1] for s in case["steps"] if s.startswith("observe ")]


def validate(doc: dict, rows: list[dict]) -> list[str]:
    """Problems of the case catalogue, as messages. Empty when it is sound."""
    problems = []
    row_ids = {r["id"] for r in rows}
    seen = set()
    for case in doc.get("cases", []):
        cid = case.get("id", "?")
        where = f"case {cid}"
        if not re.fullmatch(r"[a-z][a-z0-9-]*", cid) or cid in seen:
            problems.append(f"{where}: id is malformed or repeated")
        seen.add(cid)
        for key in ("rows", "title", "model", "watch", "steps", "clause", "quote", "basis", "derivation"):
            if not case.get(key):
                problems.append(f"{where}: {key} is missing")
        for row in case.get("rows", []):
            if row not in row_ids:
                problems.append(f"{where}: row {row} is not in the conformance register")
        try:
            neutral = load_neutral(case.get("model", ""))
        except SurveyError as exc:
            problems.append(f"{where}: {exc}")
            continue
        for ident in case.get("watch", []):
            if neutral.kind_of(ident) not in WATCHABLE:
                problems.append(f"{where}: watched element {ident} is not a task or end event of the model")
        steps = case.get("steps", [])
        for step in steps:
            if not STEP.fullmatch(step):
                problems.append(f"{where}: step {step!r} is not understood")
            elif step.startswith("complete ") and neutral.kind_of(step.split(" ", 1)[1]) != "userTask":
                problems.append(f"{where}: step {step!r} does not name a userTask")
            elif step == "timer" and not any(n["kind"] == "boundaryEvent" for n in neutral.nodes):
                problems.append(f"{where}: step timer needs a timer in the model")
        labels = observe_labels(case)
        if len(labels) != len(set(labels)) or not labels:
            problems.append(f"{where}: observe labels must be present and distinct")
        basis = case.get("basis")
        if basis not in BASES:
            problems.append(f"{where}: basis must be one of {', '.join(BASES)}")
        if (basis == "reading") != bool(case.get("reading")):
            problems.append(f"{where}: a reading is named if and only if the basis is 'reading'")
        expected = case.get("expected")
        if (basis == "none") != (expected is None):
            problems.append(f"{where}: an expectation is given if and only if the text decides")
        if expected is not None:
            if expected.get("start") not in ("ok", "raised"):
                problems.append(f"{where}: expected.start must be ok or raised")
            observations = expected.get("observations", {})
            if expected.get("start") == "raised" and observations:
                problems.append(f"{where}: nothing is expected after a start that raises")
            for label, obs in observations.items():
                if label not in labels:
                    problems.append(f"{where}: expectation for {label!r} has no observe step")
                for ident in obs.get("counts", {}):
                    if ident not in case.get("watch", []):
                        problems.append(f"{where}: expected count of {ident} is not watched")
                if set(obs) - {"ended", "counts"}:
                    problems.append(f"{where}: expectation for {label!r} has unknown keys")
        for engine in ENGINES:
            try:
                dialect(engine, neutral)
            except SurveyError as exc:
                problems.append(f"{where}: {exc}")
    return problems


def case_digest(case: dict, engine: str) -> str:
    """Fingerprint of what the engine is given for the case. A stored result that was
    measured on another fingerprint is not shown as a result of the present case."""
    neutral = load_neutral(case["model"])
    # Canonical XML, so that the fingerprint does not depend on how one Python version
    # happens to write an element.
    model = ET.canonicalize(dialect(engine, neutral), strip_text=True)
    payload = json.dumps({"steps": case["steps"], "watch": case["watch"], "model": model}, sort_keys=True)
    return hashlib.sha256(payload.encode("utf-8")).hexdigest()[:16]


# --------------------------------------------------------------------------- reach

REACHES = ("today", "extension", "no")
TOUCHES = ("script", "dialect", "harness")


def load_reach() -> dict:
    return json.loads(REACH.read_text(encoding="utf-8"))


def validate_reach(reach: dict, doc: dict, rows: list[dict]) -> list[str]:
    """Problems of the reach classification, as messages. Every register row is classified
    exactly once, and a row that has a case cannot be classified as out of reach."""
    problems = []
    capabilities = reach.get("capabilities", {})
    reasons = reach.get("reasons", {})
    for name, cap in capabilities.items():
        if cap.get("touches") not in TOUCHES or not cap.get("title") or not cap.get("work"):
            problems.append(f"reach: capability {name} needs touches ({', '.join(TOUCHES)}), a title and its work")
    row_ids = [r["id"] for r in rows]
    classified = reach.get("rows", {})
    for missing in sorted(set(row_ids) - set(classified)):
        problems.append(f"reach: register row {missing} is not classified")
    for extra in sorted(set(classified) - set(row_ids)):
        problems.append(f"reach: {extra} is not a register row")
    used = set()
    for row, entry in classified.items():
        kind = entry.get("reach")
        allowed = {"reach", "note"} | {"today": {"rest"}, "extension": {"needs"}, "no": {"reason"}}.get(kind, set())
        if kind not in REACHES:
            problems.append(f"reach: {row}: reach must be one of {', '.join(REACHES)}")
            continue
        if set(entry) - allowed:
            problems.append(f"reach: {row}: unexpected keys {sorted(set(entry) - allowed)}")
        named = entry.get("needs", []) + entry.get("rest", [])
        for cap in named:
            if cap not in capabilities:
                problems.append(f"reach: {row}: unknown capability {cap}")
        used.update(named)
        if kind == "extension" and not entry.get("needs"):
            problems.append(f"reach: {row}: an extension row names what it needs")
        if kind == "no" and entry.get("reason") not in reasons:
            problems.append(f"reach: {row}: a row out of reach names one of the reasons")
    for unused in sorted(set(capabilities) - used):
        problems.append(f"reach: capability {unused} is needed by no row")
    for case in doc.get("cases", []):
        for row in case.get("rows", []):
            if row in classified and classified[row].get("reach") != "today":
                problems.append(f"reach: {row} has the case {case.get('id')} and must be classified 'today'")
    return problems


def rows_open(reach: dict, touches: list[str]) -> list[str]:
    """The extension rows whose every need is a capability of one of the given kinds."""
    have = {name for name, cap in reach["capabilities"].items() if cap["touches"] in touches}
    return [row for row, e in reach["rows"].items() if e["reach"] == "extension" and set(e["needs"]) <= have]


def opening_order(reach: dict) -> list[dict]:
    """An order in which to add capabilities, each step the one that opens most rows for
    the capabilities it adds. A row opens when everything it needs is there. Ties go to
    the smaller step, then to the name, so that the order is the same on every run."""
    locked = {row: set(e["needs"]) for row, e in reach["rows"].items() if e["reach"] == "extension"}
    have: set[str] = set()
    steps = []
    opened_total = 0
    while locked:
        best = None
        for missing in {frozenset(needs - have) for needs in locked.values()}:
            opens = sorted(row for row, needs in locked.items() if needs - have <= missing)
            key = (-len(opens) / len(missing), len(missing), sorted(missing))
            if best is None or key < best[0]:
                best = (key, missing, opens)
        _, missing, opens = best
        have |= missing
        for row in opens:
            del locked[row]
        opened_total += len(opens)
        steps.append({"add": sorted(missing), "opens": opens, "total": opened_total})
    return steps


# --------------------------------------------------------------------------- running

def write_plan(engine: str, doc: dict, work: Path) -> Path:
    """Write the engine's models and the plan its harness reads. The plan is plain text,
    one directive per line, so that no harness needs a JSON library:

        case <id> <processId> <model path>
        watch <id>,<id>,...
        step <step>
        endcase
    """
    work.mkdir(parents=True, exist_ok=True)
    lines = []
    for case in doc["cases"]:
        neutral = load_neutral(case["model"])
        path = work / f"{case['id']}.bpmn"
        path.write_text(dialect(engine, neutral), encoding="utf-8")
        lines.append(f"case {case['id']} {neutral.process_id} {path}")
        lines.append("watch " + ",".join(case["watch"]))
        lines += [f"step {s}" for s in case["steps"]]
        lines.append("endcase")
    plan = work / "plan.txt"
    plan.write_text("\n".join(lines) + "\n", encoding="utf-8")
    return plan


def harness_command(engine: str, plan: Path, out: Path) -> tuple[list[str], dict, Path]:
    kind = ENGINES[engine]["kind"]
    env = dict(os.environ)
    if kind == "go":
        env.update({"ATLAS_SURVEY_PLAN": str(plan), "ATLAS_SURVEY_OUT": str(out)})
        return ["go", "test", "-tags", "survey", "-count=1", "-run", "^TestSurveyAtlas$", "./conformance/"], env, ROOT
    if kind == "node":
        return ["node", str(HARNESS / "bpmn-engine" / "run.js"), str(plan), str(out)], env, ROOT
    java_home = os.environ.get("ATLAS_SURVEY_JAVA_HOME_" + engine.upper().replace("-", "_"))
    if java_home:
        env["JAVA_HOME"] = java_home
        env["PATH"] = str(Path(java_home) / "bin") + os.pathsep + env.get("PATH", "")
    cmd = ["mvn", "-q", "-B", "-f", str(HARNESS / engine / "pom.xml"), "compile", "exec:java",
           f"-Dexec.args={plan} {out}"]
    return cmd, env, ROOT


def parse_output(text: str) -> dict:
    """Read a harness's output: lines that start with '@'. Everything else is ignored."""
    result = {"version": None, "runtime": None, "cases": {}}
    current = None
    for raw in text.splitlines():
        if not raw.startswith("@"):
            continue
        word, _, rest = raw[1:].partition(" ")
        rest = rest.strip()
        if word == "engine":
            result["version"] = rest
        elif word == "runtime":
            result["runtime"] = rest
        elif word == "case":
            current = {"deploy": None, "start": None, "observations": {}, "stepFailures": [], "complete": False}
            result["cases"][rest] = current
        elif current is None:
            raise SurveyError(f"harness output: {raw!r} outside a case")
        elif word in ("deploy", "start"):
            state, _, message = rest.partition(" ")
            current[word] = state
            if message:
                current[word + "Message"] = message
        elif word == "observe":
            label, *pairs = rest.split(" ")
            obs = {"counts": {}}
            for pair in pairs:
                key, _, value = pair.partition("=")
                if key == "ended":
                    obs["ended"] = value == "true"
                elif key == "incidents":
                    obs["incidents"] = int(value)
                else:
                    obs["counts"][key] = int(value)
            current["observations"][label] = obs
        elif word == "stepfail":
            step, _, message = rest.partition(" :: ")
            current["stepFailures"].append({"step": step, "message": message})
        elif word == "endcase":
            current["complete"] = True
            current = None
        else:
            raise SurveyError(f"harness output: unknown directive {raw!r}")
    return result


def atlas_version() -> str:
    sha = subprocess.run(["git", "rev-parse", "--short=12", "HEAD"], cwd=ROOT, capture_output=True, text=True).stdout.strip()
    dirty = subprocess.run(["git", "status", "--porcelain", "--", "engine", "compiler", "state", "model"],
                           cwd=ROOT, capture_output=True, text=True).stdout.strip()
    return f"commit {sha}" + (" with uncommitted engine changes" if dirty else "")


def run_engine(engine: str, doc: dict, date: str) -> dict:
    with tempfile.TemporaryDirectory(prefix=f"atlas-survey-{engine}-") as tmp:
        work = Path(tmp)
        plan = write_plan(engine, doc, work)
        out = work / "out.txt"
        cmd, env, cwd = harness_command(engine, plan, out)
        print(f"[{engine}] {' '.join(cmd)}", file=sys.stderr)
        proc = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True)
        if not out.is_file():
            raise SurveyError(f"{engine}: the harness wrote no output (exit {proc.returncode})\n{proc.stdout[-3000:]}\n{proc.stderr[-3000:]}")
        # A message that names a model names it by its place in the work directory,
        # which is new on every run: keep the file name only.
        text = out.read_text(encoding="utf-8")
        for prefix in (str(work) + os.sep, str(work).lstrip(os.sep) + os.sep):
            text = text.replace(prefix, "")
        parsed = parse_output(text)
    cases = {}
    for case in doc["cases"]:
        got = parsed["cases"].get(case["id"])
        if got is None or not got.pop("complete"):
            got = {"harnessError": "the harness did not finish the case"}
        got["digest"] = case_digest(case, engine)
        cases[case["id"]] = got
    version = atlas_version() if engine == "atlas" else parsed["version"]
    return {"engine": engine, "product": ENGINES[engine]["product"], "version": version,
            "runtime": parsed["runtime"], "measuredOn": date, "cases": cases}


def store_result(result: dict) -> Path:
    RESULTS.mkdir(parents=True, exist_ok=True)
    path = RESULTS / f"{result['engine']}.json"
    path.write_text(json.dumps(result, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    return path


def load_results() -> dict:
    results = {}
    for engine in ENGINES:
        path = RESULTS / f"{engine}.json"
        if path.is_file():
            results[engine] = json.loads(path.read_text(encoding="utf-8"))
    return results


# --------------------------------------------------------------------------- verdicts


def verdict(case: dict, engine: str, result: dict | None) -> tuple[str, list[str]]:
    """What the engine did on the case, as one of VERDICTS, with the differences found."""
    got = (result or {}).get("cases", {}).get(case["id"])
    if got is None:
        return "not measured", []
    if got.get("digest") != case_digest(case, engine):
        return "not measured", ["the case changed after the engine was measured"]
    if got.get("harnessError"):
        return "no result", [got["harnessError"]]
    if got.get("deploy") == "refused":
        return "refused", [got.get("deployMessage", "")]
    expected = case.get("expected")
    if expected is None:
        return "observed", []
    diffs = []
    if got.get("start") != expected["start"]:
        diffs.append(f"start: {got.get('start')}, expected {expected['start']}")
    if expected["start"] == "ok":
        for failure in got.get("stepFailures", []):
            diffs.append(f"step '{failure['step']}' failed: {failure['message']}")
        for label, want in expected.get("observations", {}).items():
            obs = got.get("observations", {}).get(label)
            if obs is None:
                diffs.append(f"{label}: not observed")
                continue
            if "ended" in want and obs.get("ended") != want["ended"]:
                diffs.append(f"{label}: instance {'ended' if obs.get('ended') else 'did not end'}")
            for ident, count in want.get("counts", {}).items():
                if obs["counts"].get(ident) != count:
                    diffs.append(f"{label}: {ident} ran {obs['counts'].get(ident)} times, expected {count}")
    return ("deviates" if diffs else "conforms"), diffs


def observed_text(case: dict, got: dict | None) -> str:
    """The raw observation of one engine on one case, for the detail tables."""
    if got is None:
        return "not measured"
    if got.get("harnessError"):
        return "no result: " + got["harnessError"]
    if got.get("deploy") == "refused":
        return "model refused: " + _short(got.get("deployMessage", ""))
    if got.get("start") == "raised":
        return "start raised an error: " + _short(got.get("startMessage", ""))
    parts = []
    for label in observe_labels(case):
        obs = got.get("observations", {}).get(label)
        if obs is None:
            parts.append(f"{label}: not observed")
            continue
        counts = ", ".join(f"{k}={obs['counts'].get(k)}" for k in case["watch"])
        tail = "ended" if obs.get("ended") else "not ended"
        if obs.get("incidents"):
            tail += f", {obs['incidents']} incident" + ("s" if obs["incidents"] != 1 else "")
        parts.append(f"{label}: {counts}; {tail}")
    for failure in got.get("stepFailures", []):
        parts.append(f"step '{failure['step']}' failed: {_short(failure['message'])}")
    return "<br>".join(parts)


def _short(message: str, limit: int = 320) -> str:
    message = " ".join(message.replace("|", "/").split())
    return message if len(message) <= limit else message[: limit - 1] + "…"


def expected_text(case: dict) -> str:
    expected = case.get("expected")
    if expected is None:
        return "the text does not decide"
    if expected["start"] == "raised":
        return "start raises an error"
    parts = []
    for label in observe_labels(case):
        want = expected.get("observations", {}).get(label)
        if want is None:
            continue
        bits = [f"{k}={v}" for k, v in want.get("counts", {}).items()]
        if "ended" in want:
            bits.append("ended" if want["ended"] else "not ended")
        parts.append(f"{label}: " + ", ".join(bits))
    return "<br>".join(parts)


# --------------------------------------------------------------------------- report


def render(doc: dict, rows: list[dict], results: dict, reach: dict, clauses: dict) -> str:
    cases = doc["cases"]
    engines = list(ENGINES)
    table = {c["id"]: {e: verdict(c, e, results.get(e)) for e in engines} for c in cases}
    by_row: dict[str, list[dict]] = {}
    for c in cases:
        for row in c["rows"]:
            by_row.setdefault(row, []).append(c)

    out = []
    w = out.append
    w("# Engine comparison")
    w("")
    w("<!-- Generated by scripts/engine_survey.py from conformance/survey/cases.json and")
    w("     conformance/survey/results/. Do not edit; run the script. -->")
    w("")
    w(f"What six BPMN engines do on the same models, held against {doc['standard']}.")
    w("")
    w("**Status: internal working paper.** It is no conformance claim for any engine, atlas included,")
    w("and it is not a ranking. Read the limits below before quoting a cell.")
    w("")
    w("## What was measured")
    w("")
    w("| Engine | Version | Runtime | Measured on |")
    w("|---|---|---|---|")
    for e in engines:
        r = results.get(e)
        if r is None:
            w(f"| {ENGINES[e]['product']} | not measured | | |")
        else:
            w(f"| {ENGINES[e]['product']} | {r.get('version') or 'unknown'} | {r.get('runtime') or ''} | {r['measuredOn']} |")
    w("")
    tested_rows = [r for r in rows if r["id"] in by_row]
    w(f"- **Cases:** {len(cases)}. **Register rows with at least one case:** {len(tested_rows)} of {len(rows)}.")
    w("- A cell speaks for the cases listed under it and for nothing else. A row whose cases all conform is")
    w("  not thereby supported in full; a row without a case is not thereby unsupported.")
    w("")
    w("## How to read a cell")
    w("")
    w("| Word | Meaning |")
    w("|---|---|")
    w("| conforms | The engine did what the cited clause gives for the case. |")
    w("| deviates | The engine ran the model and did something else. |")
    w("| refused | The engine did not accept the model. The message is in the case's detail. |")
    w("| observed | The text does not decide the case; the detail shows what the engine did. |")
    w("| no result | The harness did not get through the case. That says nothing about the engine. |")
    w("| not measured | No stored result for this case, or the case changed after the engine was measured. |")
    w("")
    w("An expectation has a **basis**: `text` when the quoted clause decides the case as it stands,")
    w("`reading` when it decides only under a reading that the case names. A reading is atlas's own;")
    w("another reading can turn a `deviates` into a `conforms`. The basis is given with every case.")
    w("")
    w("## Register rows")
    w("")
    w("Cases per row and engine: conforming / deviating / refused. All rows, with what the survey can")
    w("reach, follow under [Reach of the method](#reach-of-the-method).")
    w("")
    w("**Situations** says how much of a row the cases show: of the situations that the row's rules and")
    w("constraints tell apart and that can be tested today, how many a case of the row names. They are")
    w("listed in [`CLAUSE_SENTENCES.md`](CLAUSE_SENTENCES.md). The cut into situations is atlas's reading.")
    w("")
    w("| Row | Title | Cases | Situations | " + " | ".join(ENGINES[e]["label"] for e in engines) + " |")
    w("|---|---|---|---|" + "---|" * len(engines))
    for r in tested_rows:
        cs = by_row[r["id"]]
        cells = []
        for e in engines:
            vs = [table[c["id"]][e][0] for c in cs]
            if all(v == "not measured" for v in vs):
                cells.append("not measured")
                continue
            cell = f"{vs.count('conforms')} / {vs.count('deviates')} / {vs.count('refused')}"
            rest = len(vs) - vs.count("conforms") - vs.count("deviates") - vs.count("refused")
            if rest:
                cell += f" ({rest} other)"
            cells.append(cell)
        view = survey_clauses.row_view(clauses, cases, r["id"])
        touched = f"{len(view['tested'])} of {len(view['tested']) + len(view['open'])}"
        w(f"| {r['id']} | {r['title']} | {len(cs)} | {touched} | " + " | ".join(cells) + " |")
    w("")
    w("## Cases")
    w("")
    w("| Case | Row | Basis | " + " | ".join(ENGINES[e]["label"] for e in engines) + " |")
    w("|---|---|---|" + "---|" * len(engines))
    for c in cases:
        cells = [("**deviates**" if table[c["id"]][e][0] == "deviates" else table[c["id"]][e][0]) for e in engines]
        w(f"| [`{c['id']}`](#{c['id']}) | {', '.join(c['rows'])} | {c['basis']} | " + " | ".join(cells) + " |")
    w("")
    w("## Case details")
    for c in cases:
        w("")
        w(f"### {c['id']}")
        w("")
        w(f"**{c['title']}.** Rows: {', '.join(c['rows'])}. Model: [`models/{c['model']}.bpmn`](models/{c['model']}.bpmn). "
          f"Steps: {'; '.join(c['steps'])}.")
        w("")
        w(f"- **Clause:** {c['clause']}: \"{c['quote']}\"")
        w(f"- **Situations shown:** {', '.join(c['situations'])} ([list](CLAUSE_SENTENCES.md)).")
        w(f"- **Basis:** {c['basis']}." + (f" {c['reading']}" if c.get("reading") else ""))
        w(f"- **Derivation:** {c['derivation']}")
        w(f"- **Expected:** {expected_text(c).replace('<br>', '; ')}")
        if c.get("atlasRecord"):
            w(f"- **Recorded for atlas ({c['atlasRecord']['ref']}):** {c['atlasRecord']['note']}")
        w("")
        w("| Engine | Verdict | Observed |")
        w("|---|---|---|")
        for e in engines:
            got = (results.get(e) or {}).get("cases", {}).get(c["id"])
            v, diffs = table[c["id"]][e]
            if v == "not measured":
                got = None
            w(f"| {ENGINES[e]['label']} | {v} | {observed_text(c, got)} |")
    w("")
    w("## Reach of the method")
    w("")
    classified = reach["rows"]
    counts = {kind: sum(1 for e in classified.values() if e["reach"] == kind) for kind in REACHES}
    untested = [r for r in rows if r["id"] not in by_row]
    w(f"{len(untested)} of {len(rows)} register rows have no case yet. Nothing is said about them for any engine.")
    w(f"Which of them the survey could reach was estimated on {reach['assessedOn']}, by reading the register rows.")
    w("**No capability named here was tried on any engine.**")
    w("")
    w("| Reach | Rows | Meaning |")
    w("|---|---|---|")
    w(f"| today | {counts['today']} | A case of the row can be written in the present neutral subset. |")
    w(f"| extension | {counts['extension']} | No case can be written today; the row names every capability a first case needs. |")
    w(f"| no | {counts['no']} | The method cannot measure the row. |")
    w("")
    w("That an engine cannot express an element does not change a row's reach: the engine's cell then reads `refused`.")
    w("")
    w("| Row | Title | Reach | Needs, or why not | Cases |")
    w("|---|---|---|---|---|")
    for r in rows:
        e = classified[r["id"]]
        if e["reach"] == "today":
            parts = ["Rest of the row: " + ", ".join(f"`{c}`" for c in e["rest"]) + "."] if e.get("rest") else []
        elif e["reach"] == "extension":
            parts = [", ".join(f"`{c}`" for c in e["needs"]) + ("." if e.get("note") else "")]
        else:
            parts = [reach["reasons"][e["reason"]]]
        if e.get("note"):
            parts.append(e["note"])
        detail = " ".join(parts)
        w(f"| {r['id']} | {r['title']} | {e['reach']} | {detail} | {len(by_row.get(r['id'], [])) or ''} |")
    w("")
    w("### What an extension would take")
    w("")
    w("A capability touches the script only (`script`), the neutral subset and the six dialects (`dialect`),")
    w("or these and the six harnesses (`harness`). Rows: extension rows that need it for a first case.")
    w("")
    w("| Capability | What | Touches | Work | Rows |")
    w("|---|---|---|---|---|")
    for name, cap in reach["capabilities"].items():
        n = sum(1 for e in classified.values() if e["reach"] == "extension" and name in e["needs"])
        w(f"| `{name}` | {cap['title']} | {cap['touches']} | {cap['work']} | {n} |")
    w("")
    w("### How far each kind of work reaches")
    w("")
    w("| Work | Rows it opens | Rows within reach then |")
    w("|---|---|---|")
    w(f"| none: the present subset | | {counts['today']} of {len(rows)} |")
    within = counts["today"]
    allowed: list[str] = []
    labels = {"script": "the script", "dialect": "the subset and the dialects", "harness": "the harnesses too"}
    for touch in TOUCHES:
        before = len(rows_open(reach, allowed))
        allowed.append(touch)
        opened = len(rows_open(reach, allowed)) - before
        within += opened
        w(f"| capabilities that touch {labels[touch]} | {opened} | {within} of {len(rows)} |")
    w(f"| out of the method's reach | | {counts['no']} of {len(rows)} |")
    w("")
    w("### An order that opens rows fastest")
    w("")
    w("Computed from the table above: each step adds the capabilities that open most rows per capability")
    w("added. It counts rows and knows nothing about the work a capability takes.")
    w("")
    w("| Step | Add | Rows it opens | Opened so far |")
    w("|---|---|---|---|")
    for i, step in enumerate(opening_order(reach), 1):
        w(f"| {i} | {', '.join(f'`{c}`' for c in step['add'])} | {len(step['opens'])}: {', '.join(step['opens'])} | "
          f"{step['total']} of {counts['extension']} |")
    w("")
    w("## Limits")
    w("")
    w("- **The observable is narrow.** A harness counts how often a task or end event was entered and")
    w("  whether the instance ended, at the points a case names. Two engines that agree in these counts")
    w("  can still differ in what the counts do not show.")
    w("- **Each engine gets its own dialect of a model.** The dialects are generated from one neutral")
    w("  model and keep ids, nodes, flows and conditions one for one, but a task that waits, a task that")
    w("  runs by itself and a condition are written the way each engine needs them. The generated models")
    w("  are what was measured.")
    w("- **bpmn-engine and jBPM run timers in real time**, with a shortened duration; the other four are")
    w("  moved past the timer by the harness.")
    w("- **The engines ran embedded, in their default configuration**, except where the harness says")
    w("  otherwise in its source. A server product built on an engine can be configured differently.")
    w("- **One version per engine**, the one in the table above. Nothing is said about other versions.")
    w("- **Expectations are atlas's reading of the text.** Each is derived in the open, with the clause")
    w("  quoted, so that a reader can disagree with a single case.")
    w("- **Kogito is not measured.** jBPM 7 stands in the jBPM column; see the README.")
    w("")
    w("How to repeat the measurement: [`README.md`](README.md).")
    return "\n".join(out) + "\n"


# --------------------------------------------------------------------------- command line


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--check", action="store_true", help="validate the cases and fail if the report is stale")
    parser.add_argument("--run", nargs="+", metavar="ENGINE", help="measure these engines (or 'all') and store the results")
    parser.add_argument("--date", default=datetime.date.today().isoformat(), help="date recorded with --run (default: today)")
    parser.add_argument("--dialect", nargs=2, metavar=("ENGINE", "DIR"), help="write the engine's models and plan to DIR")
    parser.add_argument("--spec-text", metavar="TEXT", help="check sentences and quotes against a text extraction of the specification")
    parser.add_argument("--spec-listing", metavar="TEXT", help="print every listed sentence in full from that text")
    args = parser.parse_args(argv)

    doc = load_cases()
    rows = registry_rows()
    reach = load_reach()
    clauses = survey_clauses.load_clauses()
    problems = validate(doc, rows) + validate_reach(reach, doc, rows)
    problems += survey_clauses.validate(clauses, rows, reach, doc.get("cases", []))
    if not problems and args.spec_text:
        problems = survey_clauses.verify_text(clauses, Path(args.spec_text).read_text(encoding="utf-8"), doc["cases"])
    if problems:
        for p in problems:
            print("engine survey: " + p, file=sys.stderr)
        return 1
    if args.spec_text:
        count = sum(len(p["sentences"]) for p in clauses["passages"])
        print(f"engine survey: {count} sentences and {len(doc['cases'])} quotes stand in the text as recorded")
        return 0
    if args.spec_listing:
        print(survey_clauses.full_listing(clauses, Path(args.spec_listing).read_text(encoding="utf-8")))
        return 0

    if args.dialect:
        engine, directory = args.dialect
        if engine not in ENGINES:
            print(f"engine survey: unknown engine {engine}", file=sys.stderr)
            return 2
        print(write_plan(engine, doc, Path(directory).resolve()))
        return 0

    if args.run:
        names = list(ENGINES) if args.run == ["all"] else args.run
        for name in names:
            if name not in ENGINES:
                print(f"engine survey: unknown engine {name}", file=sys.stderr)
                return 2
        failed = False
        for name in names:
            try:
                path = store_result(run_engine(name, doc, args.date))
                print(f"[{name}] stored {path.relative_to(ROOT)}", file=sys.stderr)
            except SurveyError as exc:
                failed = True
                print(f"engine survey: {exc}", file=sys.stderr)
        if failed:
            return 1

    reports = {REPORT: render(doc, rows, load_results(), reach, clauses),
               survey_clauses.LISTING: survey_clauses.render(clauses, rows, reach, doc["cases"])}
    if args.check:
        stale = [path.name for path, text in reports.items()
                 if not path.is_file() or path.read_text(encoding="utf-8") != text]
        if stale:
            print(f"engine survey: {', '.join(stale)} is stale; run scripts/engine_survey.py", file=sys.stderr)
            return 1
        return 0
    for path, text in reports.items():
        path.write_text(text, encoding="utf-8")
    return 0


if __name__ == "__main__":
    sys.exit(main())
