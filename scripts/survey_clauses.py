#!/usr/bin/env python3
"""Clause sentences of the engine survey.

conformance/survey/clauses.json lists, passage by passage, the sentences of OMG BPMN
2.0.2 that the survey's register rows rest on, and says for each what kind of sentence
it is, which rows it belongs to and whether a case can test it. The cases name the
sentences they test. This module validates the list, checks it against a text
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
            needs = sentence.get("needs", []) + sentence.get("rest", [])
            for name in needs:
                used.add(name)
                if name not in caps:
                    problems.append(f"{at}: capability {name} is not defined")
            if (how == "extension") != bool(sentence.get("needs")):
                problems.append(f"{at}: needs is given if and only if the reach is 'extension'")
            if sentence.get("rest") and how != "today":
                problems.append(f"{at}: rest is for a sentence that is reachable today in part")
            if (how == "no") != ("reason" in sentence):
                problems.append(f"{at}: a reason is given if and only if the reach is 'no'")
            if how == "no" and sentence.get("reason") not in doc.get("reasons", {}):
                problems.append(f"{at}: reason {sentence.get('reason')!r} is not defined")
    for name in set(doc.get("capabilities", {})) - used:
        problems.append(f"clauses: capability {name} is needed by no sentence")

    known = by_id(doc)
    listed = doc.get("listedRows", [])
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
        named = case.get("sentences", [])
        if not named:
            problems.append(f"{where}: names no sentence")
        for sid in named:
            sentence = known.get(sid)
            if sentence is None:
                problems.append(f"{where}: sentence {sid} is not listed")
            elif sentence["kind"] not in BINDING or sentence.get("reach") != "today":
                problems.append(f"{where}: sentence {sid} is not a rule or constraint that can be tested today")
            elif not set(sentence["rows"]) & set(case.get("rows", [])):
                problems.append(f"{where}: sentence {sid} belongs to none of the case's rows")
        for row in case.get("rows", []):
            if row in listed and not any(row in known[s].get("rows", []) for s in named if s in known):
                problems.append(f"{where}: names no sentence of its row {row}")
    return problems


def row_view(doc: dict, cases: list[dict], row: str) -> dict:
    """The binding sentences of a row, sorted by what can be said about them. A case
    counts for a sentence under a row only if it names both."""
    view = {"tested": [], "open": [], "extension": [], "no": [], "cases": {}}
    for _, sentence in sentences(doc):
        if sentence["kind"] not in BINDING or row not in sentence["rows"]:
            continue
        named = [c["id"] for c in cases if sentence["id"] in c.get("sentences", []) and row in c["rows"]]
        view["cases"][sentence["id"]] = named
        if sentence["reach"] == "today":
            view["tested" if named else "open"].append(sentence["id"])
        else:
            view[sentence["reach"]].append(sentence["id"])
    return view


# --------------------------------------------------------------------------- the report


def _cell(text: str) -> str:
    return text.replace("|", "\\|")


def _words(sentence: dict) -> str:
    return f"{sentence['opens']} … {sentence['closes']}"


def _test(sentence: dict) -> str:
    if sentence["kind"] not in BINDING:
        return ""
    if sentence["reach"] == "today":
        rest = sentence.get("rest")
        return "today" + (f"; the rest: {', '.join(f'`{n}`' for n in rest)}" if rest else "")
    if sentence["reach"] == "extension":
        return "needs " + ", ".join(f"`{n}`" for n in sentence["needs"])
    return f"no: {sentence['reason']}"


def render(doc: dict, rows: list[dict], reach: dict, cases: list[dict]) -> str:
    titles = {r["id"]: r["title"] for r in rows}
    clauses = {r["id"]: r["clause"] for r in rows}
    listed = doc["listedRows"]
    all_sentences = [s for _, s in sentences(doc)]
    binding = [s for s in all_sentences if s["kind"] in BINDING]
    named = {sid for c in cases for sid in c.get("sentences", [])}

    out = []
    w = out.append
    w("# Clause sentences")
    w("")
    w("<!-- Generated by scripts/engine_survey.py from conformance/survey/clauses.json and")
    w("     conformance/survey/cases.json. Do not edit; run the script. -->")
    w("")
    w(f"The sentences of {doc['standard']} that the engine survey's register rows rest on, and which of")
    w("them a case tests. It is the measure for what a cell of the")
    w("[engine comparison](ENGINE_COMPARISON.md) covers: a row is tested as far as its sentences are.")
    w("")
    w("**Status: internal working paper.** The choice of passages, the kind of each sentence, its rows and")
    w("whether it can be tested are atlas's reading, made by one reader and not reviewed.")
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

    w("## Rows")
    w("")
    w("Rules and constraints per row. **Tested** are those a case names; **open** can be tested today and")
    w("have no case.")
    w("")
    w("| Row | Title | Cited clause | Reach | Sentences | Tested | Open | Need an extension | Cannot be tested |")
    w("|---|---|---|---|---|---|---|---|---|")
    views = {row: row_view(doc, cases, row) for row in listed}
    for row in listed:
        v = views[row]
        counts = [len(v["cases"]), len(v["tested"]), len(v["open"]), len(v["extension"]), len(v["no"])]
        w(f"| {row} | {titles[row]} | {clauses[row]} | {reached[row]} | " + " | ".join(str(n) for n in counts) + " |")
    w("")
    today = [s for s in binding if s["reach"] == "today" and set(s["rows"]) & set(listed)]
    w("- A sentence can belong to several rows, so the columns do not add up to the number of sentences.")
    w(f"  Counted once: {len(today)} rules and constraints of these rows can be tested today, and "
      f"{sum(1 for s in today if s['id'] in named)} of them have a case.")
    w("- **A tested sentence is not a settled one.** One case shows one situation the sentence covers.")
    w("- **The list of a row is not the whole text on its subject.** It holds what the listed passages say.")
    w("  The element definitions of clauses 8 and 10 are listed only where a case quotes them or the cited")
    w("  clause refers to them, and figures are not listed at all.")
    w("")
    for row in listed:
        v = views[row]
        w(f"### {row} · {titles[row]}")
        w("")
        for label, key in (("Tested", "tested"), ("Open", "open"), ("Need an extension", "extension"), ("Cannot be tested", "no")):
            if not v[key]:
                continue
            if key == "tested":
                items = [f"{sid} ({', '.join(f'`{c}`' for c in v['cases'][sid])})" for sid in v[key]]
            else:
                items = v[key]
            w(f"- **{label}:** " + "; ".join(items))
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
            tested = ", ".join(f"`{c['id']}`" for c in cases if s["id"] in c.get("sentences", []))
            w(f"| {s['id']} | {where} | {_cell(_words(s))} | {s['kind']} | {_cell(gist)} | "
              f"{', '.join(s.get('rows', []))} | {_test(s)} | {tested} |")
        w("")
    return "\n".join(out).rstrip("\n") + "\n"
