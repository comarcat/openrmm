#!/usr/bin/env python3
"""One base image, one pin.

The images the project builds on are pinned by tag and digest
(name:tag@sha256:...) in several files: the Dockerfile's ARG defaults, the
defaults deploy/docker-compose.prod.yml builds with from source, the choices
deploy/.env.example documents, and the images workflows start to check a
configuration (`nginx -t`). Nothing kept them together. The Dockerfile moved
the console to nginx 1.29 while the Compose default, the example and both
`nginx -t` checks stayed on 1.27.5: a build from source ran another nginx than
the release image, and CI checked the configuration against a third.

This fails when one image repository is pinned to more than one reference in
those files. CHANGELOG and the guides are not read: they record history.

Usage: check-image-pins.py [repository-root]
"""
import pathlib
import re
import sys

# A pinned reference: [registry/][namespace/]name:tag@sha256:<64 hex>.
PIN = re.compile(
    # Not inside a longer name. A hyphen may precede: Compose writes `${X:-ref}`.
    r'(?<![A-Za-z0-9._/])'
    r'((?:[a-z0-9][a-z0-9.-]*(?::[0-9]+)?/)?(?:[a-z0-9][a-z0-9._-]*/)*[a-z0-9][a-z0-9._-]*)'
    r':([A-Za-z0-9_][A-Za-z0-9._-]*)@sha256:([0-9a-f]{64})(?![0-9a-f])'
)

# The files that choose an image, relative to the repository root.
PATTERNS = (
    'Dockerfile',
    '**/Dockerfile',
    'docker-compose*.yml',
    'deploy/*.yml',
    'deploy/*.yaml',
    '.env.example',
    'deploy/.env.example',
    '.github/workflows/*.yml',
    '.github/workflows/*.yaml',
)
SKIP_PARTS = {'node_modules', '.git'}


def files(root):
    seen = set()
    for pattern in PATTERNS:
        for path in sorted(root.glob(pattern)):
            if path in seen or not path.is_file() or SKIP_PARTS & set(path.relative_to(root).parts):
                continue
            seen.add(path)
            yield path


def pins(root):
    """{repository: {reference: [where, ...]}} for every pinned reference."""
    found = {}
    for path in files(root):
        for number, line in enumerate(path.read_text(errors='replace').splitlines(), 1):
            for match in PIN.finditer(line):
                repository, tag, digest = match.groups()
                reference = f'{repository}:{tag}@sha256:{digest}'
                where = f'{path.relative_to(root).as_posix()}:{number}'
                found.setdefault(repository, {}).setdefault(reference, []).append(where)
    return found


def problems(root):
    out = []
    for repository, references in sorted(pins(root).items()):
        if len(references) < 2:
            continue
        lines = [f'{repository} is pinned {len(references)} ways; pin it the same way everywhere:']
        for reference, places in sorted(references.items()):
            lines.append(f'  {reference}')
            lines.extend(f'    {place}' for place in places)
        out.append('\n'.join(lines))
    return out


def main():
    root = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else pathlib.Path(__file__).resolve().parents[2]
    found = problems(root)
    for problem in found:
        print(problem, file=sys.stderr)
    if found:
        print(f'image pins: {len(found)} image(s) pinned more than one way', file=sys.stderr)
        return 1
    total = sum(len(refs) for refs in pins(root).values())
    print(f'image pins: {total} pinned image(s), each pinned one way')
    return 0


if __name__ == '__main__':
    sys.exit(main())
