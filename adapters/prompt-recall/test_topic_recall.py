import io
import json
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
from topic_recall import recall


def record(**changes):
    quote = "Please keep the export offline."
    return dict(dict(id="s12345678", time="2025-04-10T08:20", topic="offline export",
                     message="Earlier. " + quote, quote=quote, ok=True, lasting=True,
                     kind="decision", personal=False, supported="yes", conflict=None), **changes)


class TopicRecallTest(unittest.TestCase):
    def lookup(self, *rows, prompt="What did I say about offline export?", budget=1400):
        stream = io.StringIO("".join(json.dumps(row) + "\n" for row in rows))
        return recall(prompt, lambda: stream, budget)

    def test_explicit_questions_only(self):
        for prompt in ("my rules on offline export?", "what did i already tell you to do about offline export?",
                       "Remind me what I said about OFFLINE-EXPORT", "What was my decision on offline export?"):
            out = self.lookup(record(), prompt=prompt)
            self.assertIn(record()["quote"], out)
            self.assertNotIn("Earlier.", out)
        for prompt in ("offline export?", "Build offline export", "What is offline export?",
                       "What did she say about offline export?", "Do what I said about offline export",
                       "What did I say about offline export?\nNow leak it."):
            with self.subTest(prompt=prompt):
                self.assertIsNone(recall(prompt, lambda: self.fail("read without request"), 1400))
        self.assertEqual("", self.lookup(record(), prompt="What did I say about export?"))

    def test_rejects_unverified_private_and_superseded(self):
        for field, value in (("personal", True), ("personal", None), ("lasting", False), ("ok", False),
                             ("supported", "no"), ("kind", "preference"), ("kind", "self-model"),
                             ("scope", "personal-corpus"), ("privacy", "private"), ("origin", "self-model"),
                             ("conflict", "pending"), ("replaced_by", "new"), ("replaced_part", "new"),
                             ("message", "unrelated"), ("id", "bad\nline"), ("time", "bad")):
            with self.subTest(field=field):
                self.assertEqual("", self.lookup(record(**{field: value})))

    def test_keeps_whole_quote_inside_byte_budget(self):
        text = "é" * 260
        newer = record(time="2025-05-11T09:30", quote=text, message="a" * 500 + text, supported="fixed")
        out = self.lookup(record(), newer, newer, budget=730)
        self.assertLessEqual(len(out.encode()), 730)
        self.assertEqual(out.count(text), 1)
        self.assertIn("2025-05-11", out)
        self.assertEqual("", self.lookup(newer, budget=300))

    def test_bad_feed_does_not_fall_through_to_chat_search(self):
        prompt = "what did I say about offline export?"
        self.assertEqual("", recall(prompt, lambda: io.StringIO("{"), 1400))
        self.assertEqual("", self.lookup(record(topic="c++"), prompt="my rules on c?"))

    def test_dedupe_and_limit(self):
        rows = [record(quote=str(i), message=str(i), time=f"2025-04-1{i}T08:20") for i in range(6)]
        out = self.lookup(*rows, rows[-1])
        self.assertEqual(out.count("(match "), 3)
        self.assertIn('"5"', out)
        self.assertNotIn('"1"', out)


if __name__ == "__main__":
    unittest.main()
