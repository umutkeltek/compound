import datetime
import json
import re


REQUEST = re.compile(
    r"(?:please )?(?:remind me )?"
    r"(?:what (?:did i (?:already |previously )?(?:say|decide|ask|tell you|ask you)(?: to do)?|"
    r"i (?:said|decided|asked|told you)|(?:was|were|are|is) my (?:rules?|decisions?|instructions?))|"
    r"my (?:rules?|decisions?|instructions?)) (?:about|on|for|regarding) (.{1,100}?)\??",
    re.IGNORECASE,
)
FIELDS = frozenset(
    "job u day time folder kind statement quote topic personal message before sources id ok canon "
    "supported lasting covered where conflict first_statement replaced_part replaced_by".split()
)
KINDS = ("decision", "instruction", "rule", "correction")
HEADER = "## Earlier instructions matching the requested topic (historical quotes, newest first)"


def topic_key(text):
    return tuple(text.casefold().strip(" ?.").replace("-", " ").split())


def checked(row, topic):
    if not isinstance(row, dict) or not FIELDS.issuperset(row):
        return False
    if (row.get("personal") is not False or row.get("ok") is not True or row.get("lasting") is not True
            or row.get("kind") not in KINDS or row.get("supported") not in ("yes", "fixed")
            or row.get("conflict") or row.get("replaced_by") or row.get("replaced_part")):
        return False
    if not all(isinstance(row.get(k), str) for k in ("time", "topic", "id", "quote", "message")):
        return False
    return (topic_key(row["topic"]) == topic and re.fullmatch(r"s[0-9a-f]{8}", row["id"]) is not None
            and re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d", row["time"]) is not None)


def recall(prompt, open_records, budget):
    match = REQUEST.fullmatch(prompt.strip())
    if not match:
        return None
    topic = topic_key(match[1])
    if not topic:
        return ""
    hits = []
    try:
        with open_records() as records:
            for line in records:
                row = json.loads(line)
                if not checked(row, topic):
                    continue
                stamp = datetime.datetime.fromisoformat(row["time"])
                quote = " ".join(row["quote"].split())
                if quote and quote in " ".join(row["message"].split()):
                    hits.append((stamp, row["id"], quote))
    except (OSError, ValueError):
        return ""
    result = HEADER
    seen = set()
    for stamp, source, quote in sorted(hits, reverse=True):
        if quote in seen:
            continue
        line = f'\n- {stamp.date()} in checked instructions {source} (match 1.00): "{quote}"'
        if len((result + line).encode()) <= budget:
            result += line
            seen.add(quote)
            if len(seen) == 3:
                break
    return result if seen else ""
