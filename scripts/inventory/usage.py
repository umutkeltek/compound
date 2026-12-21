import collections
import json
import math
import os
import pathlib
import tempfile
from datetime import datetime, timezone


def stamp(epoch):
    return datetime.fromtimestamp(epoch, timezone.utc).isoformat().replace("+00:00", "Z")


def requests(rows, links):
    models = collections.Counter()
    tokens = unpriced = unlinked = 0
    estimates = []
    for request, model, count, estimate in rows:
        if count < 0 or estimate is not None and (not math.isfinite(estimate) or estimate < 0):
            raise ValueError("invalid usage")
        models[model] += 1
        tokens += count
        if estimate is None:
            unpriced += count
        else:
            estimates.append(estimate)
        if not request or not links.get(request):
            unlinked += 1
    return dict(calls=sum(models.values()), tokens=tokens, unpriced_tokens=unpriced,
                estimated_usd=round(math.fsum(estimates), 6) if estimates else None,
                unlinked_calls=unlinked, uses=[f"{m} × {n}" for m, n in models.most_common()])


def publish(path, start, end, accounts, warnings):
    identities = {(r["provider"], r["account"]) for r in accounts}
    if not accounts or len(identities) != len(accounts) or end <= start:
        raise ValueError("invalid usage window or account list")
    doc = dict(schema="compound.usage.v1", observed_at=stamp(end), accounts=accounts, warnings=warnings,
               until=stamp(end), **{"from": stamp(start)})
    path = pathlib.Path(path)
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=path.parent, mode="w", delete=False) as f:
        try:
            json.dump(doc, f, allow_nan=False)
            f.flush()
            os.fsync(f.fileno())
            os.replace(f.name, path)
        finally:
            if os.path.exists(f.name):
                os.unlink(f.name)
