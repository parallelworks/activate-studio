#!/usr/bin/env python3
"""Times searches through a running Studio's HTTP API, as the web page asks:
by words alone, then by words and meaning, and prints a line for each with
the median, the fastest and slowest request and the gufi_query runs of one.

  scripts/search_bench.py http://127.0.0.1:PORT [--rounds 5] [--library all]
      [--json FILE]

One request runs at a time. The two kinds ask for the same words: a quoted
phrase or an operator keeps meaning out of a search (gufi.WantsSemantic), so
"budget" AND "forecast" is the words-only form of budget forecast. The order
of the kinds is reversed every other round. The first request of each is
left out of the numbers and printed apart (cold). Standard library only.
"""
import argparse
import json
import statistics
import time
import urllib.parse
import urllib.request

PAIRS = [('budget forecast', '"budget" AND "forecast"'),
         ('damaged elevator in the annex', '"damaged" AND "elevator" AND "annex"'),
         ('who will repair the cooling system', '"repair" AND "chiller"'),
         ('missing passport before the flight', '"missing" AND "passport" AND "flight"'),
         ('late vendor shipment', '"late" AND "vendor" AND "shipment"')]


def ask(base, query, library):
    p = {'q': query, 'limit': 50}
    if library:
        p['library'] = library
    t = time.perf_counter()
    with urllib.request.urlopen(f'{base}/api/search?{urllib.parse.urlencode(p)}', timeout=600) as r:
        body = json.load(r)
    return (time.perf_counter() - t) * 1000, body


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument('base')
    ap.add_argument('--rounds', type=int, default=5)
    ap.add_argument('--library', default='')
    ap.add_argument('--json', help='append one JSON line for each kind to this file')
    a = ap.parse_args()
    kinds = {'meaning': [m for m, _ in PAIRS], 'words': [w for _, w in PAIRS]}
    cold, times, runs, hits, omitted = {}, {k: [] for k in kinds}, {}, {}, {}
    for k, qs in kinds.items():
        cold[k], _ = ask(a.base, qs[0], a.library)
    for n in range(a.rounds):
        for k in list(kinds)[::-1 if n % 2 else 1]:
            for q in kinds[k]:
                ms, body = ask(a.base, q, a.library)
                times[k].append(ms)
                runs[k] = body['gufi']
                hits.setdefault(k, {}).setdefault(body_kinds(body), 0)
                hits[k][body_kinds(body)] += 1
                if body.get('omitted'):
                    omitted[k] = body['omitted']
    for k in kinds:
        t = times[k]
        line = {'kind': k, 'n': len(t), 'median_ms': round(statistics.median(t), 1), 'min_ms': round(min(t), 1),
                'max_ms': round(max(t), 1), 'cold_ms': round(cold[k], 1), 'gufi_runs': len(runs[k]), 'hit_modes': hits[k]}
        if k in omitted:
            line['omitted'] = omitted[k]
        print(json.dumps(line))
        if a.json:
            with open(a.json, 'a') as f:
                f.write(json.dumps(line) + '\n')


def body_kinds(body):
    return ','.join(sorted({str(h.get('mode')) for h in body['hits']})) or 'none'


if __name__ == '__main__':
    main()
