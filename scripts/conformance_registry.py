#!/usr/bin/env python3
"""Validate and render the provisional OMG BPMN 2.0.2 candidate inventory."""
from __future__ import annotations

import argparse
import datetime
import hashlib
import json
from pathlib import Path
import re
import sys
from collections import Counter

ROOT = Path(__file__).resolve().parents[1]
REGISTRY = ROOT / "conformance" / "registry" / "registry.json"
REPORT = ROOT / "conformance" / "NORMATIVE_COVERAGE.md"
RESTART = ROOT / "conformance" / "registry" / "restart.json"
RESTART_TABLE = "conformance/recovery_midflight_test.go"
BASELINE = {"FLOW": 16, "ACT": 22, "EVT": 44, "DATA": 9, "COLL": 6, "MODEL": 8}
EXPECTED = {f"{prefix}-{index:02d}" for prefix, n in BASELINE.items() for index in range(1, n + 1)}
POSITIONS = ("top-start", "event-subprocess-start-interrupting", "event-subprocess-start-noninterrupting",
             "intermediate-catch", "boundary-interrupting", "boundary-noninterrupting", "intermediate-throw", "end")
# OMG BPMN 2.0.2 Table 10.93 (pp. 259-260). A zero denotes spec-illegal, not unsupported.
LEGALITY = {"None": "10000011", "Message": "11111111", "Timer": "11111100",
            "Error": "01001001", "Escalation": "01101111", "Cancel": "00001001",
            "Compensation": "01001011", "Conditional": "11111100", "Link": "00010010",
            "Signal": "11111111", "Terminate": "00000001", "Multiple": "11111111",
            "Parallel Multiple": "11111100"}
UNSUPPORTED: set[str] = {"ACT-22", "DATA-07", "EVT-07", "EVT-13", "EVT-20", "EVT-30", "EVT-41"}
IMPL = {"implemented", "partial", "unsupported", "unknown"}
VERIFY = {"sample-tested", "package-tested", "unverified"}
CLASSES = {"process-execution", "process-import", "process-modeling", "choreography-modeling", "bpel-execution"}
REVIEW_KEYS = {"by", "on", "against", "digest", "note"}
SIGN_OFF_KEYS = {"by", "on", "covers", "basis"}


class RegistryError(ValueError):
    """Invalid or misleading inventory."""


def need(value: bool, reason: str) -> None:
    if not value:
        raise RegistryError(reason)


def source_file(path: str) -> Path:
    need(isinstance(path, str) and bool(path) and "://" not in path, f"invalid reference: {path}")
    target = (ROOT / path).resolve()
    need(target.is_relative_to(ROOT) and target.is_file(), f"missing/outside repo: {path}")
    return target


def check_test_ref(ident: str, ref: object) -> None:
    need(isinstance(ref, str) and ref.count(":") == 1, f"{ident}: malformed test reference {ref}")
    path, name = ref.split(":", 1)
    need(re.fullmatch(r"Test\w+", name) is not None and f"func {name}(" in source_file(path).read_text(encoding="utf-8"),
         f"{ident}: missing test {ref}")


def restart_scope(data: dict) -> set:
    """The rows the restart inventory must file: process execution, implemented or partial."""
    return {r["id"] for r in data["requirements"]
            if r["conformanceClass"] == "process-execution" and r["implementation"] in {"implemented", "partial"}}


def restart_checkpoints() -> set:
    table = source_file(RESTART_TABLE).read_text(encoding="utf-8")
    return set(re.findall(r'^\s*\{"([a-z0-9-]+)", \d+, "[a-z]+"\},', table, re.M))


def validate_restart(data: dict, restart: dict) -> None:
    """CON3 inventory: every row in scope is filed once, as waiting or not, with checked evidence."""
    need(isinstance(restart, dict) and restart.get("schemaVersion") == 1, "restart: schemaVersion must be 1")
    need(re.fullmatch(r"\d{4}-\d{2}-\d{2}", str(restart.get("reviewedOn", ""))) is not None,
         "restart: reviewedOn must be a date")
    need(isinstance(restart.get("method"), str) and restart["method"].strip(), "restart: method absent")
    families = restart.get("families", [])
    ids = [f.get("id") for f in families]
    need(bool(ids) and len(ids) == len(set(ids)), "restart: family ids missing or duplicate")
    for f in families:
        need(isinstance(f.get("waitsAt"), str) and f["waitsAt"].strip(), f"restart: family {f.get('id')} says nothing")
    checkpoints = restart_checkpoints()
    scope = restart_scope(data)
    filed: list = []
    used: set = set()
    for w in restart.get("waits", []):
        row = w.get("row")
        ident = f"restart {row}"
        need(row in scope, f"{ident}: not a process-execution row that is implemented or partial")
        filed.append(row)
        fams = w.get("families", [])
        need(isinstance(fams, list) and fams and len(fams) == len(set(fams)) and set(fams) <= set(ids),
             f"{ident}: families missing, duplicate or unknown")
        used |= set(fams)
        lists = {k: w.get(k, []) for k in ("continues", "restores", "checkpoints")}
        for k, refs in lists.items():
            need(isinstance(refs, list) and len(refs) == len(set(refs)), f"{ident}: {k} not a list of distinct entries")
        for ref in lists["continues"] + lists["restores"]:
            check_test_ref(ident, ref)
        need(not set(lists["continues"]) & set(lists["restores"]), f"{ident}: a test both continues and only restores")
        unknown = set(lists["checkpoints"]) - checkpoints
        need(not unknown, f"{ident}: no such checkpoint in {RESTART_TABLE}: {sorted(unknown)}")
        if not lists["continues"] and not lists["checkpoints"]:
            need(isinstance(w.get("note"), str) and w["note"].strip(), f"{ident}: a gap must say what is missing")
    for n in restart.get("noWait", []):
        row = n.get("row")
        need(row in scope, f"restart {row}: not a process-execution row that is implemented or partial")
        need(isinstance(n.get("why"), str) and n["why"].strip(), f"restart {row}: no reason it holds no wait")
        filed.append(row)
    twice = sorted({r for r in filed if filed.count(r) > 1})
    need(not twice, f"restart: rows filed more than once: {twice}")
    need(set(filed) == scope, f"restart: rows not filed: {sorted(scope - set(filed))}")
    need(used == set(ids), f"restart: families no row uses: {sorted(set(ids) - used)}")


def restart_gaps(restart: dict) -> list:
    return [w for w in restart["waits"] if not w["continues"] and not w["checkpoints"]]


def validate(data: dict) -> None:
    need(isinstance(data, dict) and data.get("schemaVersion") == 1, "schemaVersion must be 1")
    need(data.get("standard") == "OMG BPMN 2.0.2", "wrong normative edition")
    need(data.get("target") == "process-execution", "wrong conformance class")
    reqs = data.get("requirements", [])
    need(isinstance(reqs, list), "requirements must be an array")
    reviewers = data.get("reviewers")
    need(isinstance(reviewers, list) and all(isinstance(x, str) and x.strip() for x in reviewers)
         and len(reviewers) == len(set(reviewers)), "reviewers must be a list of distinct names")
    check_sign_off(data, reviewers)
    deviations = data.get("deviations", [])
    ids = [item["id"] for item in reqs]
    need(len(ids) == len(set(ids)), "duplicate requirement id")
    need(set(ids) == EXPECTED, f"frozen CON0 IDs changed: missing={sorted(EXPECTED-set(ids))} extra={sorted(set(ids)-EXPECTED)}")
    go = source_file("conformance/scenario.go").read_text(encoding="utf-8")
    scenarios = set(re.findall(r'\{Name: "([^"]+)", Model:', go))
    pattern_source = go.split("var Patterns = []Pattern{", 1)[1].split("\n}", 1)[0]
    registered = set(re.findall(r'"(WCP-\d+)"', pattern_source))
    for item in reqs:
        ident = item["id"]
        need(isinstance(item.get("title"), str) and item["title"].strip(), f"{ident}: title absent")
        need(bool(re.fullmatch(r"\d+(?:\.\d+)*", item.get("clause", ""))), f"{ident}: invalid OMG section")
        need(item.get("conformanceClass") in CLASSES, f"{ident}: invalid conformanceClass")
        need(item.get("applicability") in {"required", "non-operational", "out-of-scope"}, f"{ident}: invalid applicability")
        need(item.get("implementation") in IMPL and item.get("verification") in VERIFY, f"{ident}: invalid status")
        check_review(item, reviewers, deviations)
        need(bool(item.get("limitations")), f"{ident}: missing context")
        if item["conformanceClass"] not in {"process-execution", "process-import"}:
            need(item["applicability"] == "out-of-scope", f"{ident}: separate conformance class counted in execution")
        source_refs = item.get("sourceRefs", [])
        need(isinstance(source_refs, list) and len(source_refs) > 0, f"{ident}: no code references")
        for path in source_refs:
            source_file(path)
        tests = item.get("testRefs", [])
        need(isinstance(tests, list), f"{ident}: testRefs not a list")
        for ref in tests:
            check_test_ref(ident, ref)
        links = item.get("scenarioIds", [])
        need(isinstance(links, list) and len(links) == len(set(links)) and set(links) <= scenarios,
             f"{ident}: missing/duplicate scenario reference")
        if item["verification"] == "sample-tested":
            need(bool(links), f"{ident}: sample evidence missing")
        elif item["verification"] == "package-tested":
            need(bool(tests), f"{ident}: package-test evidence missing")
        else:
            need(not links and not tests, f"{ident}: evidence exists but marked unverified")
    by_id = {r["id"]: r for r in reqs}
    for ident in UNSUPPORTED:
        need(by_id[ident]["implementation"] == "unsupported", f"{ident}: known gap silently marked supported")
    need(by_id["EVT-09"]["implementation"] == "partial", "intermediate timeCycle cannot be claimed fully implemented")
    need(by_id["FLOW-09"]["implementation"] == "partial",
         "an instantiating event-based gateway runs in one form only and cannot be claimed fully implemented")
    need(by_id["FLOW-08"]["implementation"] == "partial",
         "a parallel event-based gateway runs in one form only and cannot be claimed fully implemented")
    need(by_id["ACT-12"]["implementation"] == "partial",
         "a sequential ad-hoc subprocess runs with the engine choosing the order and cannot be claimed fully implemented")
    need(by_id["EVT-05"]["implementation"] == "partial",
         "a process-level conditional start reads environment values only and cannot be claimed fully implemented")
    need(by_id["ACT-01"]["applicability"] == "non-operational", "`13.1 Manual/Abstract Task exemption lost")
    need(by_id["MODEL-07"]["conformanceClass"] == "bpel-execution", "BPEL is a separate conformance class")

    events = data.get("eventPositions", [])
    need(isinstance(events, list) and len(events) == 104, "event matrix must have exactly 13x8 cells")
    keyed = {(e.get("family"), e.get("position")): e for e in events}
    need(len(keyed) == 104, "duplicate event matrix cell")
    for family, mask in LEGALITY.items():
        for i, position in enumerate(POSITIONS):
            item = keyed.get((family, position))
            ident = "EVPOS-" + family.upper().replace(" ", "-") + "-" + position.upper()
            need(item is not None and item.get("id") == ident, f"missing event cell {ident}")
            legal = mask[i] == "1"
            need(item.get("legal") is legal and item.get("clause") == "10.5.5", f"{ident}: contradicts OMG table")
            need(item.get("reviewState") == "provisional", f"{ident}: approved without review")
            if legal:
                need(item.get("applicability") == "required" and item.get("implementation") in IMPL
                     and item.get("verification") == "unverified", f"{ident}: unfounded normative pass")
            else:
                need((item.get("applicability"), item.get("implementation"), item.get("verification"))
                     == ("not-applicable", "not-applicable", "not-applicable"), f"{ident}: illegal construct counted as gap")
    need(sum(x["legal"] for x in events) == 63, "wrong event legal-cell total")
    need(keyed[("Conditional", "top-start")]["implementation"] == "unsupported", "root conditional start gap lost")

    patterns = data.get("wcp", [])
    need(isinstance(patterns, list) and len(patterns) == 43, "WCP inventory must have 43 patterns")
    need({p["id"] for p in patterns} == {f"WCP-{n}" for n in range(1, 44)}, "WCP identifier missing")
    need({p["id"] for p in patterns if p.get("suiteRegistered")} == registered,
         "WCP registration drift from scenario.go")
    need(registered == {"WCP-1", "WCP-2", "WCP-3", "WCP-4", "WCP-5", "WCP-6", "WCP-7", "WCP-16", "WCP-21"},
         "suite changed: review WCP baseline")
    for item in patterns:
        need(bool(item.get("name")) and bool(item.get("group")), "WCP title/category missing")
        need(item.get("implementation") == "unknown" and item.get("verification") == "unverified"
             and item.get("reviewState") == "provisional", f"{item['id']}: registration is not proof")
    need(next(x for x in patterns if x["id"] == "WCP-37")["name"] == "Acyclic Synchronizing Merge",
         "WCP-37 must match 2006 revised patterns source")


def cell(x: object) -> str:
    return str(x).replace("|", "\\|").replace("\n", " ").strip()


def row_digest(item: dict, deviations: list) -> str:
    """Fingerprint of what a reviewer signs: the row and the deviations recorded against it.

    The review itself is left out, so recording it does not change the digest. The tests and
    sources a row names are covered by name only; their content is not part of it.
    """
    body = {k: v for k, v in item.items() if k not in ("reviewState", "review")}
    body["deviations"] = sorted((d for d in deviations if d.get("requirement") == item.get("id")),
                                key=lambda d: d.get("id", ""))
    raw = json.dumps(body, sort_keys=True, ensure_ascii=False, separators=(",", ":"))
    return "sha256:" + hashlib.sha256(raw.encode("utf-8")).hexdigest()


def check_sign_off(data: dict, reviewers: list) -> None:
    """The denominator is approved only by a listed reviewer's recorded sign-off.

    A sign-off says who accepted the register as the denominator, when, which gates it
    covers and on what basis. It does not review any row: rows stay provisional until a
    reviewer reads them against the text (check_review)."""
    sign_off = data.get("signOff")
    if data.get("denominatorApproved") is not True:
        need(data.get("denominatorApproved") is False and data.get("reviewState") == "provisional"
             and sign_off is None, "normative denominator requires separate reviewed owner sign-off")
        return
    need(data.get("reviewState") == "owner-accepted",
         "an approved denominator needs reviewState owner-accepted: normative denominator requires separate reviewed owner sign-off")
    need(isinstance(sign_off, dict) and set(sign_off) == SIGN_OFF_KEYS,
         "approved denominator without a sign-off record (by, on, covers, basis): normative denominator requires separate reviewed owner sign-off")
    need(sign_off["by"] in reviewers, "sign-off by someone who is not a listed reviewer")
    try:
        datetime.date.fromisoformat(sign_off["on"])
    except (TypeError, ValueError):
        raise RegistryError("sign-off date is not YYYY-MM-DD") from None
    covers = sign_off["covers"]
    need(isinstance(covers, list) and len(covers) > 0
         and all(isinstance(c, str) and c.strip() for c in covers), "sign-off does not say which gates it covers")
    need(isinstance(sign_off["basis"], str) and bool(sign_off["basis"].strip()),
         "sign-off does not say on what basis it was given")


def check_review(item: dict, reviewers: list, deviations: list) -> None:
    """A row is provisional, or reviewed by a listed reviewer exactly as it now stands."""
    ident, state, review = item["id"], item.get("reviewState"), item.get("review")
    need(state in {"provisional", "reviewed"}, f"{ident}: invalid reviewState")
    if state == "provisional":
        need(review is None, f"{ident}: review recorded on a provisional row")
        return
    need(isinstance(review, dict) and set(review) <= REVIEW_KEYS, f"{ident}: reviewed without a review record")
    need(review.get("by") in reviewers, f"{ident}: reviewed by someone who is not a listed reviewer")
    try:
        datetime.date.fromisoformat(review.get("on", ""))
    except (TypeError, ValueError):
        raise RegistryError(f"{ident}: review date is not YYYY-MM-DD") from None
    need(isinstance(review.get("against"), str) and bool(review["against"].strip()),
         f"{ident}: review does not say what the row was read against")
    need("note" not in review or (isinstance(review["note"], str) and bool(review["note"].strip())),
         f"{ident}: empty review note")
    need(review.get("digest") == row_digest(item, deviations),
         f"{ident}: changed since its review; review it again (--review) or withdraw the review (--unreview)")


def apply_review(data: dict, ids: list, by: str, against: str, on: str, note: str | None = None) -> None:
    """Record a review of the named rows as they stand now."""
    by_id = {r["id"]: r for r in data["requirements"]}
    for ident in ids:
        need(ident in by_id, f"{ident}: no such requirement")
        item = by_id[ident]
        review = {"by": by, "on": on, "against": against}
        if note:
            review["note"] = note
        review["digest"] = row_digest(item, data.get("deviations", []))
        item["reviewState"] = "reviewed"
        item["review"] = review


def withdraw_review(data: dict, ids: list) -> None:
    """Set the named rows back to provisional."""
    by_id = {r["id"]: r for r in data["requirements"]}
    for ident in ids:
        need(ident in by_id, f"{ident}: no such requirement")
        by_id[ident]["reviewState"] = "provisional"
        by_id[ident].pop("review", None)


def render(data: dict) -> str:
    reqs, events, patterns = data["requirements"], data["eventPositions"], data["wcp"]
    counts = Counter(r["implementation"] for r in reqs)
    proof = Counter(r["verification"] for r in reqs)
    reviewed = [r for r in reqs if r["reviewState"] == "reviewed"]
    approved = data["denominatorApproved"]
    out = [
        "# BPMN 2.0.2 normative candidate coverage", "",
        "<!-- Generated by scripts/conformance_registry.py; do not edit manually. -->", "",
        "**No OMG conformance or certification claim. Normative denominator "
        + ("approved by the owner's sign-off below, without a review of each row.**" if approved else "NOT approved.**"), "",
        "This is a source/test inventory of candidates, not a complete SHALL-level assessment.",
        "A covering scenario or compiler test does not establish full normative semantics or crash recovery.",
        "The legacy [scenario-local report](COVERAGE.md) remains a different measure.", "",
        "## Provisional inventory", "",
        f"- Candidate requirements: **{len(reqs)}**; implementation provisionally "
        f"**{counts['implemented']}** implemented, **{counts['partial']}** partial, "
        f"**{counts['unsupported']}** unsupported, **{counts['unknown']}** unknown.",
        f"- Evidence levels: **{proof['sample-tested']}** scenario samples, "
        f"**{proof['package-tested']}** package tests, **{proof['unverified']}** unverified.",
        f"- Rows reviewed by a listed reviewer against the specification: **{len(reviewed)}** of {len(reqs)}. "
        "A review accepts a row's classification, limitations and evidence as stated; "
        "it is not a pass and does not approve the denominator.",
        f"- Event-position cells: **{sum(e['legal'] for e in events)} legal**, "
        f"**{sum(not e['legal'] for e in events)} spec-illegal**, not a normative support denominator.",
        f"- Workflow Control-Flow Patterns: **{len(patterns)}** inventoried; "
        f"**{sum(p['suiteRegistered'] for p in patterns)}** registered; "
        "**0 independently verified WCP semantics**. WCP is not OMG conformance.", "",
    ]
    if approved:
        v = data["signOff"]
        out += ["## Owner sign-off", "",
                f"Signed off by **{cell(v['by'])}** on {v['on']}. Covers:", ""]
        out += [f"- {cell(c)}" for c in v["covers"]]
        out += ["", f"Basis: {cell(v['basis'])}", "",
                "The sign-off accepts the 105 rows as the denominator and the gates above. It is not a review",
                "of any row: rows stay `provisional` until a listed reviewer reads them against the text.", ""]
    out += [
        "## Candidate requirements", "",
        "| ID | Candidate variant | OMG section | Conformance class | Applicability | Implementation | Evidence | Review |",
        "| --- | --- | --- | --- | --- | --- | --- | --- |",
    ]
    for r in reqs:
        out.append("| " + " | ".join(cell(r[k]) for k in
                   ("id", "title", "clause", "conformanceClass", "applicability", "implementation", "verification",
                    "reviewState")) + " |")
    out += ["", "## Reviewed rows", "",
            "A row is `reviewed` when a listed reviewer has read it against the cited text and accepts it as it",
            "stands. The record carries a fingerprint of the row; a row that changes afterwards fails the check",
            "until it is reviewed again or set back to `provisional`.", ""]
    if reviewed:
        out += ["| ID | Reviewed by | On | Read against | Note |", "| --- | --- | --- | --- | --- |"]
        for r in reviewed:
            v = r["review"]
            out.append(f"| {r['id']} | {cell(v['by'])} | {v['on']} | {cell(v['against'])} | {cell(v.get('note', ''))} |")
    else:
        out.append("None yet.")
    out += ["", "## Known unsupported candidates", ""]
    for r in reqs:
        if r["implementation"] == "unsupported":
            out.append(f"- **{r['id']}** {cell(r['title'])} — {cell(r['limitations'])}")
    out += ["", "A negative compile/test case proves a diagnostic only, not execution support.", "",
            "## Event legality and evidence matrix", "",
            "Legal cells show *preliminary implementation status*, never a conformance pass.", "",
            "| Family | " + " | ".join(POSITIONS) + " |",
            "| --- | " + " | ".join("---" for _ in POSITIONS) + " |"]
    grid = {(e["family"], e["position"]): e for e in events}
    for family in LEGALITY:
        cells = [(grid[(family, p)]["implementation"] if grid[(family, p)]["legal"] else "—") for p in POSITIONS]
        out.append("| " + family + " | " + " | ".join(cells) + " |")
    out += ["", "## Control-flow patterns (independent, non-normative)", "",
            "| WCP | Name | Registered scenario feature? | Semantic verification |",
            "| --- | --- | --- | --- |"]
    for p in patterns:
        out.append(f"| {p['id']} | {cell(p['name'])} | "
                   f"{'yes' if p['suiteRegistered'] else 'no'} | {p['verification']} |")
    out += ["", "## Limits and review gates", "",
            ("The 105 rows are the **owner-approved denominator**; no row is thereby reviewed."
             if approved else "The 105 rows are a **frozen candidate seed**, not an approved normative denominator."),
            "The 63 legal event-position cells need further expansion by attribute, scope,",
            "trigger combination, interruption, repetition and crash-recovery variants.",
            "OMG issue BPMN21-443 exposes the Ad-Hoc Process versus Sub-Process §13.1 ambiguity.",
            "Review [CON0 source audit](../docs/planning/bpmn-conformance-con0-audit.md) and",
            "[event legality](../docs/planning/bpmn-conformance-con0-event-matrix.md).", "",
            "Run: `python3 scripts/conformance_registry.py`", "",
            "Check: `python3 scripts/conformance_registry.py --check`", "",
            "Review a row: `python3 scripts/conformance_registry.py --review FLOW-05 --by <reviewer> "
            "--against \"<document, clause, page>\"`", ""]
    return "\n".join(out)


def main() -> int:
    args = argparse.ArgumentParser(description=__doc__)
    args.add_argument("--check", action="store_true")
    args.add_argument("--review", nargs="+", metavar="ID", help="record a review of these rows as they stand")
    args.add_argument("--unreview", nargs="+", metavar="ID", help="set these rows back to provisional")
    args.add_argument("--by", help="the reviewer; must be listed under reviewers in the register")
    args.add_argument("--against", help="what the rows were read against: document, clause, page")
    args.add_argument("--note", help="optional remark kept with the review")
    args.add_argument("--on", help="review date, YYYY-MM-DD; today if omitted")
    opts = args.parse_args()
    try:
        data = json.loads(REGISTRY.read_text(encoding="utf-8"))
        if opts.review or opts.unreview:
            need(not opts.check, "--check does not go with --review or --unreview")
            if opts.unreview:
                withdraw_review(data, opts.unreview)
            if opts.review:
                need(bool(opts.by) and bool(opts.against), "--review needs --by and --against")
                apply_review(data, opts.review, opts.by, opts.against,
                             opts.on or datetime.date.today().isoformat(), opts.note)
            validate(data)
            REGISTRY.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        validate(data)
        validate_restart(data, json.loads(RESTART.read_text(encoding="utf-8")))
        report = render(data)
        if opts.check:
            current = REPORT.read_text(encoding="utf-8") if REPORT.is_file() else ""
            if current != report:
                import difflib
                sys.stderr.writelines(difflib.unified_diff(
                    current.splitlines(True), report.splitlines(True),
                    fromfile="checked-in", tofile="generated"))
                raise RegistryError("generated report out of date: run python3 scripts/conformance_registry.py")
        else:
            REPORT.write_text(report, encoding="utf-8")
    except (OSError, json.JSONDecodeError, RegistryError) as exc:
        print(f"CONFORMANCE REGISTRY ERROR: {exc}", file=sys.stderr)
        return 1
    print("CON0/CON1 provisional inventory validated")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
