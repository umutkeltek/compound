# Explicit instruction lookup

Call `topic_recall.recall(prompt, open_records, budget)` only for a verified interactive user. Supply a zero-argument reader for the local checked statements feed and a byte limit. Keep this lookup separate from ambient search. Never supply a transcript, archive or model profile.

A return value of `None` means the existing hook should handle the prompt. An empty string means an explicit request had no safe answer. In that case do not fall back to raw messages. Otherwise deliver the returned block as historical evidence. The match value 1.00 denotes equality of normalized topic labels. It says nothing about whether a past instruction still applies.

Only checked, lasting, supported, nonpersonal decisions, rules, corrections and instructions are eligible. A quote must occur in the original message after whitespace normalization. Unknown fields, conflicts and partial or full replacements are excluded. At most three distinct whole quotes fit, newest first. The adapter writes nothing and does not call a model.

Run `python3 -I -B adapters/prompt-recall/test_topic_recall.py` from the checkout.
