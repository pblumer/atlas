"""Guards of the clause sentences: the list, its check against a text and its report."""
from __future__ import annotations

from copy import deepcopy
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import engine_survey as survey  # noqa: E402
import survey_clauses as clauses  # noqa: E402

FOOT = "Business Process Model and Notation (BPMN), v2.0.2"

# A small specification: a contents line, a clause that runs over a page break and has a
# table with a label column and a list, and the clause after it.
TEXT = f"""
            9.1 Things ................ 7
{FOOT}                    6
9.1 Things

A Thing is a thing. Each Thing that arrives is counted
once.

Figure 9.1 – A Thing

 Table 9.1 – Thing semantics
 Operational Semantics      The Thing is activated if
                              • one token has arrived and
                                 - no other Thing is non-
7                    {FOOT}
                                   operational.
 Exception Issues           The Thing throws nothing.

9.2 Other things
A Thing is a thing.
8                    {FOOT}
"""


def sentence(sid, opens, closes, full, page, kind="rule", **more):
    squashed = clauses.squash(full)
    entry = {"id": sid, "page": page, "opens": opens, "closes": closes, "chars": len(squashed),
             "digest": clauses.digest(squashed), "kind": kind, "gist": "g"}
    if kind in clauses.BINDING:
        entry.update(rows=["FLOW-03"], reach="today")
    entry.update(more)
    return entry


def small() -> dict:
    return {"standard": "S", "listedOn": "2026-01-01", "extraction": "x", "kinds": {k: k for k in clauses.KINDS},
            "reasons": {"not-observable": "n"}, "capabilities": {}, "listedRows": ["FLOW-03"],
            "passages": [{
                "id": "9.1", "clause": "9.1", "heading": "9.1 Things", "until": "9.2 Other things", "complete": True,
                "skipped": ["Figure 9.1 – A Thing", "Table 9.1 – Thing semantics", "Operational Semantics", "Exception Issues"],
                "sentences": [
                    sentence("9.1-01", "A Thing is a thing.", "a thing.", "A Thing is a thing.", 7, kind="context"),
                    sentence("9.1-02", "Each Thing that arrives", "counted once.", "Each Thing that arrives is counted once.", 7),
                    sentence("9.1-03", "The Thing is activated if", "non-operational.",
                             "The Thing is activated if one token has arrived and no other Thing is non-operational.", 7),
                    sentence("9.1-04", "The Thing throws nothing.", "throws nothing.", "The Thing throws nothing.", 8),
                ]}]}


class TextTests(unittest.TestCase):
    def test_squash_drops_layout_and_list_markers_and_keeps_hyphens(self):
        self.assertEqual(clauses.squash("  • one token and\n   - no other\tnon-\n operational"), "onetokenandnoothernon-operational")

    def test_the_running_foot_is_no_text_and_gives_the_page(self):
        spec = clauses.SpecText(TEXT)
        self.assertNotIn(clauses.squash(FOOT), spec.norm)
        self.assertEqual(spec.page_of(spec.norm.index("AThingisathing.")), 7)
        self.assertEqual(spec.page_of(spec.norm.index("TheThingthrowsnothing.")), 8)

    def test_a_sound_list_stands_in_the_text(self):
        self.assertEqual(clauses.verify_text(small(), TEXT), [])

    def test_the_sentence_is_found_under_its_heading_and_not_where_it_stands_again(self):
        spec = clauses.SpecText(TEXT)
        spans, problems = clauses.locate(spec, small()["passages"][0])
        self.assertEqual(problems, [])
        self.assertLess(spans[0][0], spec.norm.index("9.2Otherthings"))
        self.assertEqual(spec.readable(*spans[2]),
                         "The Thing is activated if • one token has arrived and - no other Thing is non- operational.")

    def test_a_sentence_left_out_of_a_complete_passage_is_noticed(self):
        doc = small()
        del doc["passages"][0]["sentences"][1]
        self.assertIn("text that is not listed", " ".join(clauses.verify_text(doc, TEXT)))
        doc = small()
        del doc["passages"][0]["sentences"][3]
        self.assertIn("after the last sentence stands text that is not listed", " ".join(clauses.verify_text(doc, TEXT)))
        doc["passages"][0]["complete"] = False
        self.assertEqual(clauses.verify_text(doc, TEXT), [])

    def test_a_changed_sentence_a_wrong_page_and_a_wrong_quote_are_noticed(self):
        self.assertIn("9.1-02 was not found", " ".join(clauses.verify_text(small(), TEXT.replace("counted", "weighed"))))
        doc = small()
        doc["passages"][0]["sentences"][3]["page"] = 7
        self.assertIn("stands on page 8, not 7", " ".join(clauses.verify_text(doc, TEXT)))
        cases = [{"id": "a", "quote": "The Thing is activated if one token has arrived"}, {"id": "b", "quote": "The Thing is deactivated"}]
        self.assertEqual(clauses.verify_text(small(), TEXT, cases), ["case b: the quote does not stand in the text"])

    def test_the_full_listing_reads_the_sentences_from_the_text(self):
        self.assertIn("**9.1-02** (p. 7, rule) Each Thing that arrives is counted once.", clauses.full_listing(small(), TEXT))


class ListTests(unittest.TestCase):
    def setUp(self):
        self.doc = clauses.load_clauses()
        self.rows = survey.registry_rows()
        self.reach = survey.load_reach()
        self.cases = survey.load_cases()["cases"]

    def problems(self, doc=None, reach=None, cases=None) -> str:
        return " | ".join(clauses.validate(doc or self.doc, self.rows, reach or self.reach, cases or self.cases))

    def first(self, doc, kind):
        return next(s for _, s in clauses.sentences(doc) if s["kind"] == kind)

    def test_the_list_is_sound(self):
        self.assertEqual(self.problems(), "")

    def test_every_row_within_reach_today_is_listed_with_a_sentence_to_test(self):
        today = {row for row, e in self.reach["rows"].items() if e["reach"] == "today"}
        self.assertLessEqual(today, set(self.doc["listedRows"]))
        reach = deepcopy(self.reach)
        reach["rows"]["ACT-01"] = {"reach": "today"}
        self.assertIn("row ACT-01 is reachable today and none of its sentences can be tested today", self.problems(reach=reach))
        reach["rows"]["EVT-02"] = {"reach": "today"}
        self.assertIn("row EVT-02 is reachable today and its sentences are not listed", self.problems(reach=reach))

    def test_breakage_of_a_sentence_is_caught(self):
        for change, message in [
            (lambda s: s.update(rows=["FLOW-99"]), "row FLOW-99 is not in the conformance register"),
            (lambda s: s.update(rows=[]), "belongs to at least one row"),
            (lambda s: s.update(reach="extension", needs=["teleport"]), "capability teleport is not defined"),
            (lambda s: s.update(reach="extension"), "needs is given if and only if"),
            (lambda s: s.update(reach="no"), "a reason is given if and only if"),
            (lambda s: s.update(reach="no", reason="mood"), "reason 'mood' is not defined"),
            (lambda s: s.update(kind="hint"), "kind must be one of"),
            (lambda s: s.update(digest="xyz"), "digest is missing or malformed"),
            (lambda s: s.update(id="1.1-01"), "id must begin with its clause"),
        ]:
            doc = deepcopy(self.doc)
            target = next(s for _, s in clauses.sentences(doc) if s["kind"] == "rule" and s["reach"] == "today")
            change(target)
            self.assertIn(message, self.problems(doc=doc), message)
        doc = deepcopy(self.doc)
        self.first(doc, "context").update(rows=["FLOW-01"])
        self.assertIn("only a rule or a constraint has rows and a reach", self.problems(doc=doc))
        doc = deepcopy(self.doc)
        doc["capabilities"]["variables"] = {"touches": "harness", "title": "t", "work": "w"}
        self.assertIn("capability variables is already defined in reach.json", self.problems(doc=doc))

    def test_a_sentence_to_test_today_names_its_situations_or_the_sentence_it_restates(self):
        today = [s for _, s in clauses.sentences(self.doc) if s["kind"] in clauses.BINDING and s["reach"] == "today"]
        self.assertTrue(all(("situations" in s) != ("restates" in s) for s in today))
        self.assertFalse(any("situations" in s or "restates" in s for _, s in clauses.sentences(self.doc) if s not in today))

        def broken(sid, change):
            doc = deepcopy(self.doc)
            change(clauses.by_id(doc)[sid])
            return self.problems(doc=doc)
        either = "names either its situations or the sentence it restates"
        self.assertIn(either, broken("13.4.3-10", lambda s: s.pop("situations")))
        self.assertIn(either, broken("13.4.3-10", lambda s: s.update(restates="13.4.2-08")))
        self.assertIn(either, broken("13.4.3-06", lambda s: s.update(situations=[{"id": "a", "what": "w"}])))
        self.assertIn("situations are lettered a, b, c in order", broken("13.4.3-09", lambda s: s["situations"][1].update(id="x")))
        self.assertIn("situation a does not say what it is", broken("13.4.3-10", lambda s: s["situations"][0].pop("what")))
        self.assertIn("no situation can be tested today", broken("13.4.3-10", lambda s: s["situations"][0].update(needs=["variables"])))
        self.assertIn("capability teleport is not defined", broken("13.4.3-09", lambda s: s["situations"][1].update(needs=["teleport"])))
        self.assertIn("restates 13.4.3-11, which is not a sentence with situations", broken("13.4.3-11", lambda s: s.update(restates="13.4.3-11")))
        self.assertIn("restates 13.4.2-09, which is not a sentence with situations", broken("13.4.3-11", lambda s: s.update(restates="13.4.2-09")))
        self.assertIn("situation 13.4.3-10.a: names a row that neither its sentence nor a sentence restating it belongs to",
                      broken("13.4.3-10", lambda s: s["situations"][0].update(rows=["FLOW-04"])))
        # 13.4.3-03 belongs to FLOW-05 and FLOW-06; its one situation of FLOW-06 is the cycle.
        self.assertIn("sentence 13.4.3-03: no situation that can be tested today belongs to its row FLOW-06",
                      broken("13.4.3-03", lambda s: s["situations"][5].update(rows=["FLOW-05"])))

    def test_a_situation_belongs_to_the_rows_of_its_sentence_and_of_those_restating_it(self):
        on = {sid: rows for _, _, sid, rows in clauses.situations(self.doc)}
        self.assertEqual(on["13.4.3-10.a"], ["FLOW-05", "FLOW-13"])
        self.assertEqual(on["13.4.3-03.f"], ["FLOW-06"])  # named by the situation
        # 13.3.2-08 (FLOW-11, FLOW-15, ACT-21) restates 13.3.1-08 (FLOW-11, FLOW-15).
        self.assertEqual(on["13.3.1-08.a"], ["FLOW-11", "FLOW-15", "ACT-21"])
        self.assertEqual(clauses.rest(clauses.by_id(self.doc)["13.2-02"]), ["several-instances", "message-events", "collaboration"])

    def test_a_case_names_situations_of_its_rows_that_can_be_tested_today(self):
        def with_case(**change):
            cases = deepcopy(self.cases)
            cases[0].update(change)
            return self.problems(cases=cases)
        self.assertEqual(self.cases[0]["rows"], ["FLOW-05"])
        self.assertIn("names no situation", with_case(situations=[]))
        self.assertIn("names sentences; a case names situations", with_case(sentences=["13.4.3-08"]))
        self.assertIn("situation 13.4.3-08 is not listed", with_case(situations=["13.4.3-08"]))
        self.assertIn("situation 13.4.3-08.z is not listed", with_case(situations=["13.4.3-08.z"]))
        self.assertIn("situation 13.4.3-11.a is not listed", with_case(situations=["13.4.3-11.a"]))  # it restates
        self.assertIn("situation 13.4.1-03.a belongs to none of the case's rows", with_case(situations=["13.4.1-03.a"]))
        self.assertIn("situation 13.4.3-03.f belongs to none of the case's rows", with_case(situations=["13.4.3-03.f"]))
        self.assertIn("names no situation of its row FLOW-04", with_case(rows=["FLOW-05", "FLOW-04"]))
        self.assertIn("situation 13.2-02.b cannot be tested today", with_case(rows=["FLOW-01"], situations=["13.2-02.b"]))
        self.assertEqual(clauses.case_sentences(self.cases[0]), ["13.4.3-08", "13.4.3-09", "8.4.13-14"])

    def test_a_case_counts_for_a_situation_only_under_a_row_it_names(self):
        shared = "13.4.3-09.b"  # the default sentence of Table 13.3 belongs to FLOW-05 and FLOW-13
        under_05 = clauses.row_view(self.doc, self.cases, "FLOW-05")
        under_13 = clauses.row_view(self.doc, self.cases, "FLOW-13")
        self.assertIn("incl-split-every-true", under_05["cases"][shared])
        self.assertNotIn("incl-split-every-true", under_13["cases"][shared])
        self.assertIn("incl-split-default-cond-true", under_13["cases"][shared])
        self.assertEqual(sorted(under_05["tested"] + under_05["open"]), sorted(under_05["cases"]))
        self.assertEqual(under_05["cases"]["13.4.3-03.c"], ["incl-join-waits", "incl-join-two-on-one-flow"])
        self.assertEqual(under_05["restating"], ["13.4.3-11"])
        self.assertEqual(under_05["no"], ["13.4.3-06"])
        act = clauses.row_view(self.doc, self.cases, "ACT-21")
        self.assertIn("13.5.3-02.c", act["later"])
        self.assertNotIn("13.5.3-02.c", act["cases"])
        self.assertEqual(clauses.row_view(self.doc, self.cases, "ACT-01")["what"], {})

    def test_every_situation_within_reach_has_a_case_under_each_of_its_rows(self):
        # Since the cases for the open situations were written. A new situation without a
        # case is to be recorded here with its reason, not left to be found in the report.
        left = {(row, sid) for row in self.doc["listedRows"]
                for sid in clauses.row_view(self.doc, self.cases, row)["open"]}
        self.assertEqual(left, set())

    def test_the_text_is_not_reproduced(self):
        for _, s in clauses.sentences(self.doc):
            self.assertNotIn("text", s)
            self.assertLessEqual(len(s["opens"].split()), 3, s["id"])
            self.assertLessEqual(len(s["closes"].split()), 2, s["id"])

    def test_report_has_not_drifted(self):
        self.assertEqual(clauses.LISTING.read_text(encoding="utf-8"),
                         clauses.render(self.doc, self.rows, self.reach, self.cases))

    def test_report_counts_and_names_what_is_open(self):
        text = clauses.render(self.doc, self.rows, self.reach, self.cases)
        count = sum(1 for _ in clauses.sentences(self.doc))
        self.assertIn(f"**Sentences:** {count},", text)
        every = list(clauses.situations(self.doc))
        now = [sid for _, x, sid, _ in every if not x.get("needs")]
        self.assertIn(f"- **Situations:** {len(every)}. {len(now)} can be tested today, {len(every) - len(now)} wait for a capability.", text)
        shown = sum(1 for sid in now if clauses.tested_by(self.cases, sid))
        self.assertIn(f"- **With a case:** {shown} of {len(now)}, counted once and under any row.", text)
        self.assertIn("| 13.4.3-03.c | Another token can reach an incoming flow that has no token, and none that has one: "
                      "the gateway waits for it. | `incl-join-waits`, `incl-join-two-on-one-flow` |", text)
        self.assertIn("| 13.4.3-10.a | Every condition of an inclusive split is false and it has no default flow: an exception. "
                      "| `incl-split-no-route` |", text)
        self.assertIn("- **Later** (`several-instances`): 13.2-02.b", text)
        self.assertIn("| today, as 13.4.3-10 |", text)
        self.assertIn("| ACT-01 | Generic task and manual task | 13.3 | extension |", text)


if __name__ == "__main__":
    unittest.main()
