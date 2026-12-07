#!/usr/bin/env python3
"""Clause sentences of the engine survey.

conformance/survey/clauses.json lists, passage by passage, the sentences of OMG BPMN
2.0.2 that the survey's register rows rest on, and says for each what kind of sentence
it is, which rows it belongs to and whether a case can test it. A sentence that can be
tested is cut into the situations its words tell apart, and the cases name the
situations they show. This module validates the list, checks it against a text
extraction of the specification, and writes conformance/survey/CLAUSE_SENTENCES.md.

The specification's text is not in the repository. A sentence is identified by where
it stands, its first three and last two words, its length and a digest of its text; the
check against the text needs the reader's own copy (scripts/engine_survey.py
--spec-text). Everything else runs without it.
"""

from __future__ import annotations

import hashlib
import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SURVEY = ROOT / "conformance" / "survey"
CLAUSES = SURVEY / "clauses.json"
LISTING = SURVEY / "CLAUSE_SENTENCES.md"

KINDS = ("rule", "constraint", "permission", "context")
BINDING = ("rule", "constraint")
REACHES = ("today", "extension", "no")
TOUCHES = ("script", "dialect", "harness")

# The running foot of a page: the page number on one side of the document's title.
FOOTER = re.compile(r"^\s*(?:(\d+)\s+)?Business Process Model and Notation \(BPMN\), v2\.0\.2(?:\s+(\d+))?\s*$")


def load_clauses() -> dict:
    return json.loads(CLAUSES.read_text(encoding="utf-8"))


# --------------------------------------------------------------------------- text


def _kept(line: str):
    """The characters of a line that sentences are compared on, with their index in
    the line: no white space, no bullet, no dash that stands alone as a list marker."""
    for i, ch in enumerate(line):
        if ch.isspace() or ch == "•":
            continue
        if ch == "-" and (i == 0 or line[i - 1].isspace()) and (i + 1 == len(line) or line[i + 1].isspace()):
            continue
        yield i, ch


def squash(text: str) -> str:
    return "".join(ch for line in text.splitlines() for _, ch in _kept(line))


def digest(squashed: str) -> str:
    return hashlib.sha256(squashed.encode("utf-8")).hexdigest()[:12]


class SpecText:
    """A text extraction of the specification, reduced to what sentences are compared
    on. Line breaks, layout, list markers and the running foot of every page are
    dropped, so the comparison does not depend on how the extraction broke a line."""

    def __init__(self, raw: str):
        self.raw = raw
        chars, self.offsets, self.page_ends = [], [], []
        pos = 0
        for line in raw.splitlines(keepends=True):
            foot = FOOTER.match(line.strip("\r\n\f"))
            if foot and (foot.group(1) or foot.group(2)):
                self.page_ends.append((pos, int(foot.group(1) or foot.group(2))))
            else:
                for i, ch in _kept(line):
                    chars.append(ch)
                    self.offsets.append(pos + i)
            pos += len(line)
        self.norm = "".join(chars)

    def page_of(self, index: int) -> int | None:
        raw = self.offsets[index]
        for pos, page in self.page_ends:
            if pos > raw:
                return page
        return None

    def readable(self, start: int, end: int) -> str:
        """The sentence between two positions as running text."""
        raw = self.raw[self.offsets[start]:self.offsets[end - 1] + 1]
        lines = [ln for ln in raw.splitlines() if not FOOTER.match(ln)]
        return " ".join(" ".join(lines).split())


def _skippable(passage: dict):
    parts = sorted({squash(s) for s in passage.get("skipped", [])}, key=len, reverse=True)
    return re.compile("(?:" + "|".join(re.escape(p) for p in parts if p) + ")*") if parts else re.compile("")


def locate(spec: SpecText, passage: dict) -> tuple[list[tuple[int, int]], list[str]]:
    """Where the passage's sentences stand in the text, and what is wrong.

    The sentences are looked for one after the other. In a passage listed as complete,
    whatever stands between the heading, two sentences and the next heading has to be
    one of the passage's `skipped` strings (headings, captions, table labels): a
    sentence that was left out shows up as text that is not accounted for."""
    where = f"passage {passage.get('id', '?')}"
    norm, skip = spec.norm, _skippable(passage)
    heading, until = squash(passage["heading"]), squash(passage["until"])
    complete = passage.get("complete", False)
    sentences = passage["sentences"]

    def occurrences(sentence, begin):
        opens, i = squash(sentence["opens"]), begin
        while True:
            i = norm.find(opens, i)
            if i < 0:
                return
            if digest(norm[i:i + sentence["chars"]]) == sentence["digest"]:
                yield i
            i += 1

    start, reasons = None, []
    for p in occurrences(sentences[0], 0):
        h = norm.rfind(heading, 0, p)
        if h < 0:
            continue
        gap = norm[h + len(heading):p]
        if complete and not skip.fullmatch(gap):
            reasons.append(f"{where}: between the heading and the first sentence stands text that is not listed: {gap[:80]!r}")
            continue
        start = p
        break
    if start is None:
        return [], reasons or [f"{where}: sentence {sentences[0]['id']} was not found under the heading {passage['heading']!r}"]

    spans, problems, cursor = [], [], start
    for n, sentence in enumerate(sentences):
        found = start if n == 0 else next(occurrences(sentence, cursor), None)
        if found is None:
            problems.append(f"{where}: sentence {sentence['id']} was not found after the one before it")
            return spans, problems
        if n and complete and not skip.fullmatch(norm[cursor:found]):
            problems.append(f"{where}: before sentence {sentence['id']} stands text that is not listed: {norm[cursor:found][:80]!r}")
        end = found + sentence["chars"]
        if not norm[found:end].endswith(squash(sentence["closes"])):
            problems.append(f"{where}: sentence {sentence['id']} does not end with its closing words")
        if spec.page_of(found) != sentence["page"]:
            problems.append(f"{where}: sentence {sentence['id']} stands on page {spec.page_of(found)}, not {sentence['page']}")
        spans.append((found, end))
        cursor = end
    u = norm.find(until, cursor)
    if u < 0:
        problems.append(f"{where}: the heading that follows, {passage['until']!r}, was not found")
    elif complete and not skip.fullmatch(norm[cursor:u]):
        problems.append(f"{where}: after the last sentence stands text that is not listed: {norm[cursor:u][:80]!r}")
    return spans, problems


def verify_text(doc: dict, raw: str, cases: list[dict] = ()) -> list[str]:
    """Problems of the list when held against a text extraction of the specification:
    a sentence that is not there as recorded, text of a complete passage that no
    sentence accounts for, and a case's quote that does not stand in the text."""
    spec = SpecText(raw)
    problems = []
    for passage in doc["passages"]:
        problems += locate(spec, passage)[1]
    for case in cases:
        if squash(case.get("quote", "")) not in spec.norm:
            problems.append(f"case {case['id']}: the quote does not stand in the text")
    return problems


def full_listing(doc: dict, raw: str) -> str:
    """Every listed sentence in full, read from the reader's own copy of the text."""
    spec = SpecText(raw)
    out = [f"# Clause sentences in full ({doc['standard']})", "",
           "Read from a local text extraction of the specification. Not part of the repository.", ""]
    for passage in doc["passages"]:
        spans, problems = locate(spec, passage)
        out += [f"## {passage['heading']}", ""]
        out += [f"- PROBLEM: {p}" for p in problems]
        for sentence, (a, b) in zip(passage["sentences"], spans):
            out.append(f"- **{sentence['id']}** (p. {sentence['page']}, {sentence['kind']}) {spec.readable(a, b)}")
        out.append("")
    return "\n".join(out)


# --------------------------------------------------------------------------- the list


def sentences(doc: dict):
    for passage in doc["passages"]:
        for sentence in passage["sentences"]:
            yield passage, sentence


def by_id(doc: dict) -> dict:
    return {s["id"]: s for _, s in sentences(doc)}


def capabilities(doc: dict, reach: dict) -> dict:
    return {**reach["capabilities"], **doc.get("capabilities", {})}


def situations(doc: dict):
    """Every situation once, as (sentence, situation, id, rows). A situation belongs to
    the rows it names, or else to the rows of its sentence and of the sentences that
    restate that sentence."""
    restated = {}
    for _, sentence in sentences(doc):
        if sentence.get("restates"):
            restated.setdefault(sentence["restates"], []).extend(sentence.get("rows", []))
    for _, sentence in sentences(doc):
        own = list(dict.fromkeys(sentence.get("rows", []) + restated.get(sentence["id"], [])))
        for situation in sentence.get("situations", []):
            yield sentence, situation, f"{sentence['id']}.{situation.get('id', '?')}", situation.get("rows") or own


def rest(sentence: dict) -> list[str]:
    """The capabilities the situations of a sentence wait for."""
    return list(dict.fromkeys(n for x in sentence.get("situations", []) for n in x.get("needs", [])))


def validate(doc: dict, rows: list[dict], reach: dict, cases: list[dict]) -> list[str]:
    """Problems of the list and of the cases' references into it. Empty when sound."""
    problems = []
    row_ids = {r["id"] for r in rows}
    caps = capabilities(doc, reach)
    for name in set(doc.get("capabilities", {})) & set(reach["capabilities"]):
        problems.append(f"clauses: capability {name} is already defined in reach.json")
    for name, cap in doc.get("capabilities", {}).items():
        if cap.get("touches") not in TOUCHES or not cap.get("title") or not cap.get("work"):
            problems.append(f"clauses: capability {name} needs touches, title and work")
    seen, used = set(), set()
    for passage in doc.get("passages", []):
        where = f"passage {passage.get('id', '?')}"
        for key in ("id", "clause", "heading", "until", "sentences"):
            if not passage.get(key):
                problems.append(f"{where}: {key} is missing")
        if not isinstance(passage.get("complete"), bool):
            problems.append(f"{where}: complete must be true or false")
        for sentence in passage.get("sentences", []):
            sid = sentence.get("id", "?")
            at = f"sentence {sid}"
            if not sid.startswith(passage.get("clause", "?") + "-") or sid in seen:
                problems.append(f"{at}: id must begin with its clause and be used once")
            seen.add(sid)
            for key in ("opens", "closes", "gist"):
                if not sentence.get(key):
                    problems.append(f"{at}: {key} is missing")
            if not isinstance(sentence.get("page"), int) or not isinstance(sentence.get("chars"), int):
                problems.append(f"{at}: page and chars must be numbers")
            if not re.fullmatch(r"[0-9a-f]{12}", sentence.get("digest", "")):
                problems.append(f"{at}: digest is missing or malformed")
            kind = sentence.get("kind")
            if kind not in KINDS:
                problems.append(f"{at}: kind must be one of {', '.join(KINDS)}")
            for row in sentence.get("rows", []):
                if row not in row_ids:
                    problems.append(f"{at}: row {row} is not in the conformance register")
            if kind not in BINDING:
                if sentence.get("rows") or "reach" in sentence:
                    problems.append(f"{at}: only a rule or a constraint has rows and a reach")
                continue
            if not sentence.get("rows"):
                problems.append(f"{at}: a {kind} belongs to at least one row")
            how = sentence.get("reach")
            if how not in REACHES:
                problems.append(f"{at}: reach must be one of {', '.join(REACHES)}")
            for name in sentence.get("needs", []) + rest(sentence):
                used.add(name)
                if name not in caps:
                    problems.append(f"{at}: capability {name} is not defined")
            if (how == "extension") != bool(sentence.get("needs")):
                problems.append(f"{at}: needs is given if and only if the reach is 'extension'")
            if ("situations" in sentence) + ("restates" in sentence) != (how == "today"):
                problems.append(f"{at}: a sentence that can be tested today, and no other, names either its situations or the sentence it restates")
            letters = [x.get("id") for x in sentence.get("situations", [])]
            if letters != list("abcdefghijklmnopqrstuvwxyz"[:len(letters)]):
                problems.append(f"{at}: situations are lettered a, b, c in order")
            for x in sentence.get("situations", []):
                if not x.get("what"):
                    problems.append(f"{at}: situation {x.get('id')} does not say what it is")
            if "situations" in sentence and all(x.get("needs") for x in sentence["situations"]):
                problems.append(f"{at}: no situation can be tested today")
            if (how == "no") != ("reason" in sentence):
                problems.append(f"{at}: a reason is given if and only if the reach is 'no'")
            if how == "no" and sentence.get("reason") not in doc.get("reasons", {}):
                problems.append(f"{at}: reason {sentence.get('reason')!r} is not defined")
    for name in set(doc.get("capabilities", {})) - used:
        problems.append(f"clauses: capability {name} is needed by no sentence")

    known = by_id(doc)
    listed = doc.get("listedRows", [])
    every = {sid: (sentence, x, on) for sentence, x, sid, on in situations(doc)}
    for sentence in known.values():
        if "restates" not in sentence:
            continue
        target = known.get(sentence["restates"])
        if target is None or "situations" not in target or target is sentence:
            problems.append(f"sentence {sentence['id']}: restates {sentence['restates']}, which is not a sentence with situations")
    for sid, (sentence, x, on) in every.items():
        own = set(sentence.get("rows", [])) | {r for s in known.values() if s.get("restates") == sentence["id"] for r in s.get("rows", [])}
        if not set(x.get("rows", [])) <= own:
            problems.append(f"situation {sid}: names a row that neither its sentence nor a sentence restating it belongs to")
        if not set(on) & set(listed):
            problems.append(f"situation {sid}: belongs to no row whose sentences are listed")
    for sentence in known.values():
        if sentence.get("kind") not in BINDING or sentence.get("reach") != "today":
            continue
        source = sentence.get("restates", sentence["id"])
        for row in sentence.get("rows", []):
            if not any(s["id"] == source and row in on and not x.get("needs") for s, x, on in every.values()):
                problems.append(f"sentence {sentence['id']}: no situation that can be tested today belongs to its row {row}")
    for row in listed:
        if row not in row_ids:
            problems.append(f"clauses: listed row {row} is not in the conformance register")
        elif not any(row in s.get("rows", []) for s in known.values()):
            problems.append(f"clauses: listed row {row} has no sentence")
    for row, entry in reach.get("rows", {}).items():
        if entry.get("reach") != "today":
            continue
        if row not in listed:
            problems.append(f"clauses: row {row} is reachable today and its sentences are not listed")
        elif not any(row in s.get("rows", []) and s.get("reach") == "today" for s in known.values()):
            problems.append(f"clauses: row {row} is reachable today and none of its sentences can be tested today")
    for case in cases:
        where = f"case {case.get('id', '?')}"
        named = case.get("situations", [])
        if not named:
            problems.append(f"{where}: names no situation")
        if "sentences" in case:
            problems.append(f"{where}: names sentences; a case names situations")
        for sid in named:
            if sid not in every:
                problems.append(f"{where}: situation {sid} is not listed")
            elif every[sid][1].get("needs"):
                problems.append(f"{where}: situation {sid} cannot be tested today")
            elif not set(every[sid][2]) & set(case.get("rows", [])):
                problems.append(f"{where}: situation {sid} belongs to none of the case's rows")
        for row in case.get("rows", []):
            if row in listed and not any(row in every[sid][2] for sid in named if sid in every):
                problems.append(f"{where}: names no situation of its row {row}")
    return problems


def tested_by(cases: list[dict], sid: str, row: str | None = None) -> list[str]:
    """The cases that name a situation; under a row, those that also name the row."""
    return [c["id"] for c in cases if sid in c.get("situations", []) and (row is None or row in c["rows"])]


def case_sentences(case: dict) -> list[str]:
    """The sentences whose situations a case names."""
    return list(dict.fromkeys(sid.rsplit(".", 1)[0] for sid in case.get("situations", [])))


def row_view(doc: dict, cases: list[dict], row: str) -> dict:
    """What can be said about a row: its situations, sorted into those a case tests,
    those that are open and those that wait for a capability; the sentences that say
    again what another says; and the sentences that cannot be tested today. A case
    counts for a situation under a row only if it names both."""
    view = {"sentences": [], "tested": [], "open": [], "later": [], "restating": [], "extension": [], "no": [],
            "cases": {}, "what": {}}
    for _, sentence in sentences(doc):
        if sentence["kind"] not in BINDING or row not in sentence["rows"]:
            continue
        view["sentences"].append(sentence["id"])
        if sentence["reach"] != "today":
            view[sentence["reach"]].append(sentence["id"])
        elif "restates" in sentence:
            view["restating"].append(sentence["id"])
    for _, x, sid, on in situations(doc):
        if row not in on:
            continue
        view["what"][sid] = x
        if x.get("needs"):
            view["later"].append(sid)
            continue
        view["cases"][sid] = tested_by(cases, sid, row)
        view["tested" if view["cases"][sid] else "open"].append(sid)
    return view


# --------------------------------------------------------------------------- the report


def _cell(text: str) -> str:
    return text.replace("|", "\\|")


def _words(sentence: dict) -> str:
    return f"{sentence['opens']} … {sentence['closes']}"


def _needs(names: list[str]) -> str:
    return ", ".join(f"`{n}`" for n in names)


def _test(sentence: dict) -> str:
    if sentence["kind"] not in BINDING:
        return ""
    if sentence["reach"] == "extension":
        return "needs " + _needs(sentence["needs"])
    if sentence["reach"] == "no":
        return f"no: {sentence['reason']}"
    if "restates" in sentence:
        return f"today, as {sentence['restates']}"
    now = [x["id"] for x in sentence["situations"] if not x.get("needs")]
    later = [f"{x['id']} ({_needs(x['needs'])})" for x in sentence["situations"] if x.get("needs")]
    return "today: " + ", ".join(now) + (f"; later: {', '.join(later)}" if later else "")


def _what(situation: dict) -> str:
    return _cell(situation["what"] + (f" *{situation['note']}*" if situation.get("note") else ""))


def render(doc: dict, rows: list[dict], reach: dict, cases: list[dict]) -> str:
    titles = {r["id"]: r["title"] for r in rows}
    clauses = {r["id"]: r["clause"] for r in rows}
    listed = doc["listedRows"]
    all_sentences = [s for _, s in sentences(doc)]
    known = by_id(doc)
    binding = [s for s in all_sentences if s["kind"] in BINDING]
    every = list(situations(doc))
    now = [sid for _, x, sid, _ in every if not x.get("needs")]

    out = []
    w = out.append
    w("# Clause sentences")
    w("")
    w("<!-- Generated by scripts/engine_survey.py from conformance/survey/clauses.json and")
    w("     conformance/survey/cases.json. Do not edit; run the script. -->")
    w("")
    w(f"The sentences of {doc['standard']} that the engine survey's register rows rest on, the")
    w("situations those sentences tell apart, and which situations a case shows. It is the measure for")
    w("what a cell of the [engine comparison](ENGINE_COMPARISON.md) covers: a row is tested as far as its")
    w("situations are, and its open situations are the cases still to write.")
    w("")
    w("**Status: internal working paper.** The choice of passages, the kind of each sentence, its rows,")
    w("whether it can be tested and the situations it is cut into are atlas's reading, made by one reader")
    w("and not reviewed.")
    w("")
    w("## What is listed")
    w("")
    w(f"- **Listed on:** {doc['listedOn']}. **Passages:** {len(doc['passages'])}. **Sentences:** {len(all_sentences)},")
    w(f"  of which {len(binding)} are rules or constraints.")
    reached = {row: reach["rows"][row]["reach"] for row in listed}
    beyond = [row for row in listed if reached[row] != "today"]
    w(f"- **Rows whose sentences are listed:** {len(listed)} of {len(rows)}: the {len(listed) - len(beyond)} rows the survey can reach today"
      + (f", and {', '.join(beyond)}, which the list showed to be out of reach for now." if beyond else "."))
    w("- **The text is not reproduced.** A sentence is given by its place, its first three and last two")
    w("  words, and a gist in our words. The gist is no substitute for the sentence; read the sentence in")
    w("  the specification. `scripts/engine_survey.py --spec-listing TEXT` prints every sentence in full")
    w("  from your own copy of the text. (A sentence of five words or fewer is thereby given in full.)")
    w("- **Checked against the text by hand, not in CI.** `--spec-text TEXT` finds every sentence in a text")
    w(f"  extraction of the PDF ({doc['extraction']}) by its digest and checks its page. In a passage listed as")
    w("  complete it also checks that nothing stands between two sentences but headings, captions and table")
    w("  labels, so a sentence cannot be left out unnoticed.")
    w("")
    w("### Kinds of sentence")
    w("")
    w("| Kind | Meaning | Sentences |")
    w("|---|---|---|")
    for kind in KINDS:
        w(f"| {kind} | {doc['kinds'][kind]} | {sum(1 for s in all_sentences if s['kind'] == kind)} |")
    w("")
    w("Only rules and constraints belong to rows and can be tested. For each the list says whether a case")
    w("in the survey's present subset can test it (`today`), what it needs first (the capabilities of")
    w("[the comparison's reach section](ENGINE_COMPARISON.md#reach-of-the-method), and those below), or why")
    w("the survey cannot test it:")
    w("")
    for name, text in doc["reasons"].items():
        w(f"- `{name}`: {text}")
    w("")
    if doc.get("capabilities"):
        w("Capabilities that only sentences need:")
        w("")
        w("| Capability | What it adds | Touches | What it takes |")
        w("|---|---|---|---|")
        for name, cap in doc["capabilities"].items():
            w(f"| `{name}` | {cap['title']} | {cap['touches']} | {cap['work']} |")
        w("")

    w("## Situations")
    w("")
    w("One sentence often speaks of several states of affairs, and a case shows one. A sentence that can be")
    w("tested today is therefore cut into the **situations** its own words tell apart, and a case names the")
    w("situations it shows. A situation is written `<sentence>.<letter>`.")
    w("")
    w("What counts as a situation:")
    w("")
    w("- each direction of an \"if and only if\", and the one direction of an \"only if\";")
    w("- each alternative or kind the sentence names (\"Activity or Gateway\", \"if set … if not set\");")
    w("- one and several, where the sentence says \"each\", \"every\" or \"all\";")
    w("- for a condition under which something is activated, also the state in which it does not hold;")
    w("- nothing the sentence does not speak of. Where a situation rests on more than the words, its note")
    w("  says so.")
    w("")
    w("A sentence that says again what another listed sentence says names that sentence (\"today, as …\")")
    w("and has no situations of its own; the situations of the other count for its rows as well. A")
    w("situation that needs a capability the survey lacks is listed and waits (\"later\").")
    w("")
    w(f"- **Sentences that can be tested today:** {sum(1 for s in binding if s['reach'] == 'today')}, of which "
      f"{sum(1 for s in binding if 'situations' in s)} have situations and {sum(1 for s in binding if 'restates' in s)} say again what another says.")
    w(f"- **Situations:** {len(every)}. {len(now)} can be tested today, {len(every) - len(now)} wait for a capability.")
    w(f"- **With a case:** {sum(1 for sid in now if tested_by(cases, sid))} of {len(now)}, counted once and under any row.")
    w("- **The cut is a reading.** Another reader can cut a sentence into more situations or fewer, so")
    w("  \"k of n\" measures the cases against this list and not against the specification. A situation")
    w("  with a case is shown once, in one model; that is not proof for every model.")
    w("- **A case names the situations whose state of affairs its model sets up and whose outcome its")
    w("  expectation states**, among the sentences of its rows. What a model also passes through on the")
    w("  way (a start, an end) is not named.")
    w("")
    w("## Rows")
    w("")
    w("Per row: its rules and constraints, the situations of those that can be tested today, and the")
    w("sentences that cannot. **Tested** situations are named by a case of the row; **open** ones can be")
    w("tested today and have no such case; **later** ones wait for a capability.")
    w("")
    w("| Row | Title | Cited clause | Reach | Sentences | Situations today | Tested | Open | Later | Sentences needing an extension | Sentences that cannot be tested |")
    w("|---|---|---|---|---|---|---|---|---|---|---|")
    views = {row: row_view(doc, cases, row) for row in listed}
    for row in listed:
        v = views[row]
        counts = [len(v["sentences"]), len(v["tested"]) + len(v["open"]), len(v["tested"]), len(v["open"]), len(v["later"]),
                  len(v["extension"]), len(v["no"])]
        w(f"| {row} | {titles[row]} | {clauses[row]} | {reached[row]} | " + " | ".join(str(n) for n in counts) + " |")
    w("")
    w("- A sentence and a situation can belong to several rows, so the columns do not add up to the totals")
    w("  above. A situation that a case of one row shows stays open under its other rows until a case of")
    w("  those rows names it.")
    w("- **The list of a row is not the whole text on its subject.** It holds what the listed passages say.")
    w("  The element definitions of clauses 8 and 10 are listed only where a case quotes them or the cited")
    w("  clause refers to them, and figures are not listed at all.")
    w("")
    for row in listed:
        v = views[row]
        w(f"### {row} · {titles[row]}")
        w("")
        if v["tested"] or v["open"]:
            w("| Situation | What it is | Cases |")
            w("|---|---|---|")
            for sid in sorted(v["tested"] + v["open"], key=list(v["what"]).index):
                shown = ", ".join(f"`{c}`" for c in v["cases"][sid]) or "**open**"
                w(f"| {sid} | {_what(v['what'][sid])} | {shown} |")
            w("")
        for sid in v["later"]:
            w(f"- **Later** ({_needs(v['what'][sid]['needs'])}): {sid} {v['what'][sid]['what']}")
        if v["restating"]:
            w("- **Said again by:** " + "; ".join(f"{sid} (as {known[sid]['restates']})" for sid in v["restating"]))
        for label, key in (("Sentences that need an extension", "extension"), ("Sentences that cannot be tested", "no")):
            if v[key]:
                w(f"- **{label}:** " + "; ".join(v[key]))
        w("")

    w("## Passages")
    w("")
    w("Every sentence once, in the order of the text. A passage marked complete lists every sentence")
    w("between its heading and the next; an extract lists the sentences named and no others.")
    w("")
    for passage in doc["passages"]:
        pages = sorted({s["page"] for s in passage["sentences"]})
        span = f"p. {pages[0]}" if len(pages) == 1 else f"pp. {pages[0]}–{pages[-1]}"
        w(f"### {passage['heading']}")
        w("")
        w(f"{span}; {'complete' if passage['complete'] else 'extract'}."
          + (f" {passage['note']}" if passage.get("note") else ""))
        w("")
        w("| Sentence | Page | Opens … closes | Kind | Gist (our words) | Rows | Test | Cases |")
        w("|---|---|---|---|---|---|---|---|")
        for s in passage["sentences"]:
            gist = s["gist"] + (f" *{s['note']}*" if s.get("note") else "")
            where = f"{s['page']}" + (f", {s['source']}" if s.get("source") else "")
            tested = ", ".join(f"`{c['id']}`" for c in cases if s["id"] in case_sentences(c))
            w(f"| {s['id']} | {where} | {_cell(_words(s))} | {s['kind']} | {_cell(gist)} | "
              f"{', '.join(s.get('rows', []))} | {_test(s)} | {tested} |")
        w("")
    return "\n".join(out).rstrip("\n") + "\n"
