#!/usr/bin/env python3
"""Writes a synthetic library shaped like a large mail export: one text file
for each message, in folders by subject, a few of which hold thousands.

  scripts/email_corpus.py DIR [--files 29000] [--folders 400] [--seed 1]

About 70% of the files go to five big folders (30, 25, 20, 15 and 10% of
them), the rest to --folders small ones of uneven size. The text is made up
from the word lists below: no real mail, names or addresses. The same
arguments write the same bytes, so timings on two hosts are of one corpus.
DIR must be new or empty. Standard library only.
"""
import argparse
import random
import sys
from pathlib import Path

BIG = [('facilities', 30), ('project-updates', 25), ('purchasing', 20), ('travel', 15), ('weekly-reports', 10)]
TOPICS = {
    'facilities': 'boiler chiller roof elevator badge parking lighting generator plumbing thermostat loading-dock sprinkler',
    'project-updates': 'milestone prototype schedule review requirement test-plan integration interface defect baseline drawing release',
    'purchasing': 'invoice quote vendor shipment contract discount warranty receipt purchase-order delivery catalog refund',
    'travel': 'flight hotel itinerary reimbursement rental-car conference registration per-diem passport layover train mileage',
    'weekly-reports': 'summary progress backlog staffing budget forecast variance training safety inventory downtime overtime',
    'science': 'turbulence mesh solver airfoil viscosity sensor calibration wind-tunnel pressure boundary-layer vortex residual',
    'computing': 'cluster scheduler filesystem backup password login server network storage compiler license workstation',
    'people': 'interview onboarding vacation benefits payroll mentor workshop retirement birthday volunteer handbook survey',
}
VERBS = 'review approve replace postpone inspect confirm update measure repair compare archive collect finish explain reschedule'.split()
ADJ = 'late early revised final missing damaged spare quarterly temporary urgent minor duplicate approved unexpected seasonal'.split()
PLACES = 'the north building|room 214|the main lab|the warehouse|the second floor|the test stand|the front office|the annex|the workshop|the records room'.split('|')
FIRST = 'Avery Blake Casey Devon Ellis Finley Harper Jordan Kendall Logan Morgan Parker Quinn Reese Rowan Sawyer Skyler Taylor'.split()
LAST = 'Alder Birch Cedar Dogwood Elm Fir Hazel Juniper Laurel Maple Oak Pine Rowe Spruce Teak Willow'.split()
DAYS = 'Monday Tuesday Wednesday Thursday Friday'.split()
MONTHS = 'Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec'.split()
SHAPES = [
    'Please {v} the {a} {t} for {p} before {d}.',
    'The {t} from {p} is {a}, so we need to {v} the {u} first.',
    'I asked {n} to {v} the {t} and send {c} copies to {p}.',
    'Reference {r}: the {a} {t} and the {u} do not agree by {c} units.',
    'Can you {v} {c} of the {a} items and tell {n} what the {t} will cost?',
    'After the {t} on {d}, {n} will {v} the {u} at {p}.',
    'We found {c} {a} entries in the {t}; {n} thinks the {u} caused them.',
    'The {u} can wait, but the {t} at {p} has to be ready by {d}.',
]


def words(topic):
    return [w.replace('-', ' ') for w in TOPICS[topic].split()]


def person(r):
    return f'{r.choice(FIRST)} {r.choice(LAST)}'


def sentence(r, ws, other):
    return r.choice(SHAPES).format(
        v=r.choice(VERBS), a=r.choice(ADJ), t=r.choice(ws), u=r.choice(other), p=r.choice(PLACES),
        d=r.choice(DAYS), n=person(r), c=r.randint(2, 900), r=f'{r.choice("ABCDEFGH")}{r.randint(10000, 99999)}')


def message(r, topic):
    ws, other = words(topic), words(r.choice(list(TOPICS)))
    a, b = person(r), person(r)
    addr = lambda p: p.lower().replace(' ', '.') + '@example.com'
    subject = f'{r.choice(ADJ).capitalize()} {r.choice(ws)} {r.choice(["question", "update", "request", "notes", "follow up"])}'
    head = [f'From: {a} <{addr(a)}>', f'To: {b} <{addr(b)}>',
            f'Date: {r.randint(1, 28)} {r.choice(MONTHS)} {r.randint(2012, 2025)} {r.randint(7, 18):02d}:{r.randint(0, 59):02d}:00 +0000',
            f'Subject: {subject}', '', f'{b.split()[0]},', '']
    # A few KB each: most are short, and one in ten quotes an earlier message.
    paras = r.choices([2, 3, 4, 6, 9], [3, 4, 4, 2, 1])[0]
    body = []
    for _ in range(paras):
        body += [' '.join(sentence(r, ws, other) for _ in range(r.randint(3, 7))), '']
    if r.random() < 0.1:
        body += [f'On {r.choice(DAYS)}, {b} wrote:'] + ['> ' + sentence(r, ws, other) for _ in range(r.randint(4, 12))] + ['']
    return subject, '\n'.join(head + body + ['Thanks,', a, ''])


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument('dir', type=Path)
    ap.add_argument('--files', type=int, default=29000)
    ap.add_argument('--folders', type=int, default=400, help='small folders, beside the five big ones')
    ap.add_argument('--seed', type=int, default=1)
    a = ap.parse_args()
    if a.dir.exists() and any(a.dir.iterdir()):
        sys.exit(f'{a.dir} is not empty')
    r = random.Random(a.seed)
    in_big = a.files * 7 // 10
    plan = [(name, name, in_big * share // 100) for name, share in BIG]
    left = a.files - sum(n for _, _, n in plan)
    small = [(f'subjects/{t}/{i:03d}', t) for i in range(a.folders) for t in [r.choice(list(TOPICS))]]
    sizes = [0] * len(small)
    for i in r.choices(range(len(small)), [1 / (i + 5) for i in range(len(small))], k=left):
        sizes[i] += 1
    plan += [(d, t, n) for (d, t), n in zip(small, sizes) if n]
    total = 0
    for folder, topic, n in plan:
        d = a.dir / folder
        d.mkdir(parents=True, exist_ok=True)
        for i in range(n):
            subject, text = message(r, topic)
            (d / f'{i:05d} {subject}.txt').write_text(text, encoding='utf-8', newline='\n')
            total += len(text)
    print(f'{sum(n for *_, n in plan)} files, {total / 1e6:.1f} MB, {len(plan)} folders; the largest: ' +
          ', '.join(f'{d} {n}' for d, _, n in plan[:5]))


if __name__ == '__main__':
    main()
