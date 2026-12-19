#!/usr/bin/env python3
"""Rules that keep release credentials away from code a release need not trust.

1. Every action is pinned to a full commit SHA.
2. A workflow that runs on release tags restores no Actions cache: setup-go
   runs with `cache: false`, and nothing uses actions/cache. Branch runs write
   that cache while running tests, npm packages and actions, and whatever they
   leave in it would end up in what the release builds and signs.
3. A job whose setup-go step saves a Go cache runs npm only as
   `npm ci --ignore-scripts`, because install scripts are npm packages' code.
4. Signing key material (the Apple certificate and its password, the update
   signing keys) goes in the env of the one step that uses it, never in the
   env of a whole job or workflow. Comparing such a secret with '' to learn
   whether it exists is allowed anywhere.
5. A Docker layer cache is read and written only off release tags.
6. A job that holds signing key material runs only GitHub's own actions
   (actions/*). Any other tool, above all a program an action downloads when
   the job runs (Syft), runs in a job without the keys and without the job's
   OIDC token.
7. A job that holds signing key material or may request an OIDC token takes
   artifacts by ID (`artifact-ids:`), never by name or pattern. Every job of a
   run can delete an artifact of that run and upload another under its name;
   the replacement has another ID.
8. Every image a workflow starts with `docker run` is pinned by digest
   (name:tag@sha256:...): a tag alone is a name its registry can point at
   other code tomorrow. The reference is written in the command, or in a shell
   variable the same step sets, with its digest. A variable may instead take
   a command's output, when that command reads the reference from a file kept
   pinned in turn (a Compose file, .github/trivy/Dockerfile).
9. An image build that reads a Docker layer cache (`cache-from`) rebuilds the
   stage it ships: `no-cache-filters` names its `target`. That stage runs
   `apk upgrade`, whose result changes when Alpine publishes a fix while
   nothing it reads changes, so a cached copy outlives the fix until the base
   image's digest moves.
10. An image build that uses the Actions cache (`type=gha`) gives
    `cache-from` and `cache-to` a `scope` that names its `target`. Without
    one every image shares the scope `buildkit`, and each export replaces
    that scope's index: an image finds its build stages in the cache only
    when it was the last image exported, and otherwise rebuilds them all.

The parsing is line-based on purpose. The runner's Python has no YAML parser,
and these workflows keep one layout: jobs at two spaces, steps at six.

Usage: check-workflow-policy.py [workflows-dir]
"""
import pathlib
import re
import shlex
import sys

KEY_MATERIAL = {
    'APPLE_SIGNING_P12',
    'APPLE_SIGNING_P12_PASSWORD',
    'RMM_SIGNING_KEY',
    'RMM_SIGNING_KEY_P256',
}

USES = re.compile(r'^\s*(?:-\s+)?uses:\s*([^\s#]+)')
PINNED = re.compile(r'^[^@\s]+@[0-9a-f]{40}$')
JOB = re.compile(r'^  ([A-Za-z0-9_-]+):\s*$')
JOB_KEY = re.compile(r'^    [A-Za-z_-]+:')
STEP = re.compile(r'^      - ')
RUN = re.compile(r'^(\s*)(?:-\s+)?run:\s*(.*)$')
SECRET = re.compile(r'secrets\.([A-Za-z0-9_]+)')
EXISTENCE = r"secrets\.{}\s*(?:!=|==)\s*''"
NPM = re.compile(r'(?:^|[\s;&|(])(?:npm|npx|pnpm|yarn)(?:\s|$)')
NPM_OK = re.compile(r'\bnpm\b.*\bci\b.*--ignore-scripts')
GHA_CACHE = re.compile(r'^\s*(cache-from|cache-to):\s*(.*)$')
KEY_JOB_ACTION = re.compile(r'^actions/[A-Za-z0-9_.-]+@')
ID_TOKEN = re.compile(r'(?:^\s+|[{,]\s*)id-token:\s*write\b')
WRITE_ALL = re.compile(r'^\s*permissions:\s*write-all\b')
PERMISSIONS_KEY = re.compile(r'^    permissions:')
WITH_BLOCK = re.compile(r'^(\s*)(?:-\s+)?with:\s*(.*)$')
WITH_KV = re.compile(r'^([A-Za-z0-9_-]+):\s*(.*)$')
TAG_GUARD = "startsWith(github.ref, 'refs/tags/')"
TEMPLATE = re.compile(r'^\$\{\{\s*(.*?)\s*\}\}$')
DOCKER_RUN = re.compile(r'(?:^|[\s;&|(])docker\s+(?:container\s+)?run\s+(.*)$')
DIGEST = re.compile(r'@sha256:[0-9a-f]{64}$')
SHELL_VAR = re.compile(r'^\$(?:\{([A-Za-z_][A-Za-z0-9_]*)\}|([A-Za-z_][A-Za-z0-9_]*))$')
ASSIGNMENT = re.compile(r'^(?:export\s+|local\s+|readonly\s+)?([A-Za-z_][A-Za-z0-9_]*)=(.*)$')
COMMAND_OUTPUT = re.compile(r'^"?\$\(')
# The `docker run` options that take no value. Any other option takes the next
# word as its value, unless it is written --option=value.
RUN_FLAGS = {
    '--rm', '-d', '--detach', '-i', '--interactive', '-t', '--tty', '-it', '-ti',
    '--init', '--privileged', '--read-only', '--no-healthcheck', '-P', '--publish-all',
}


def parse(path):
    """Returns (preamble, jobs): numbered lines before `jobs:`, and for each
    job its job-level lines and the numbered lines of each of its steps."""
    preamble, jobs, current, in_jobs = [], {}, None, False
    for n, line in enumerate(path.read_text().splitlines(), 1):
        if line.rstrip() == 'jobs:':
            in_jobs = True
            continue
        if not in_jobs:
            preamble.append((n, line))
            continue
        match = JOB.match(line)
        if match:
            current = {'head': [], 'steps': [], 'in_steps': False}
            jobs[match.group(1)] = current
            continue
        if current is None:
            continue
        if line.rstrip() == '    steps:':
            current['in_steps'] = True
            continue
        if current['in_steps'] and JOB_KEY.match(line):
            current['in_steps'] = False
        if not current['in_steps']:
            current['head'].append((n, line))
            continue
        if STEP.match(line):
            current['steps'].append([])
        if current['steps']:
            current['steps'][-1].append((n, line))
    return preamble, jobs


def uses_of(step):
    for _, line in step:
        match = USES.match(line)
        if match:
            return match.group(1)
    return ''


def commands(step):
    """The shell lines of a step's `run:`, one-line or block form."""
    block_indent = None
    for n, line in step:
        if block_indent is not None:
            if line.strip() and len(line) - len(line.lstrip()) <= block_indent:
                block_indent = None
            elif line.strip() and not line.strip().startswith('#'):
                yield n, line.strip()
                continue
            else:
                continue
        match = RUN.match(line)
        if match:
            rest = match.group(2).strip()
            if rest in ('|', '>', '|-', '>-', '|+', '>+'):
                block_indent = len(match.group(1))
            elif rest:
                yield n, rest


def shell_commands(step):
    """A step's shell commands, each with its `\\` continuation lines joined,
    numbered by the line it starts on."""
    start, parts = None, []
    for n, line in commands(step):
        if start is None:
            start = n
        if line.endswith('\\'):
            parts.append(line[:-1].strip())
            continue
        parts.append(line)
        yield start, ' '.join(parts)
        start, parts = None, []
    if parts:
        yield start, ' '.join(parts)


def run_image(command):
    """The image a `docker run` command starts, '' if none can be told apart,
    None if the command is no `docker run`."""
    match = DOCKER_RUN.search(command)
    if not match:
        return None
    try:
        words = shlex.split(match.group(1))
    except ValueError:
        return ''
    takes_value = False
    for word in words:
        if takes_value:
            takes_value = False
        elif word.startswith('-'):
            takes_value = '=' not in word and word not in RUN_FLAGS
        else:
            return word
    return ''


def unpinned_image(image, values):
    """Why a `docker run` image is not pinned by digest; '' when it is. values
    holds the shell variables the step sets, as written."""
    var = SHELL_VAR.match(image)
    if var:
        name = var.group(1) or var.group(2)
        value = values.get(name)
        if value is None:
            return f'an image from ${name}, which the step does not set'
        if COMMAND_OUTPUT.match(value):
            return ''
        image = clean_yaml_scalar(value)
    elif '$' in image:
        return f'an image named with variables ({image})'
    if DIGEST.search(image):
        return ''
    return f'image {image}' if image else 'an image the check cannot find'


def clean_yaml_scalar(raw):
    val = raw.strip()
    if val.startswith('#'):
        return ''
    val = re.sub(r'\s+#.*$', '', val).strip()
    if len(val) >= 2 and val[0] == val[-1] and val[0] in ("'", '"'):
        val = val[1:-1].strip()
    return val


def with_inputs(step):
    """The key/value pairs inside a step's `with:` block (empty if none or flow)."""
    inputs = {}
    with_indent = None
    key_indent = None
    for _, line in step:
        if with_indent is not None:
            stripped = line.strip()
            if not stripped or stripped.startswith('#'):
                continue
            indent = len(line) - len(line.lstrip())
            if indent <= with_indent:
                with_indent = None
                key_indent = None
            else:
                if key_indent is None:
                    key_indent = indent
                if indent == key_indent:
                    match = WITH_KV.match(stripped)
                    if match:
                        inputs[match.group(1)] = clean_yaml_scalar(match.group(2))
                continue
        match = WITH_BLOCK.match(line)
        if match and not clean_yaml_scalar(match.group(2)):
            with_indent = len(match.group(1))
            key_indent = None
    return inputs


def grants_oidc(lines):
    for _, line in lines:
        code = line.split('#', 1)[0]
        if ID_TOKEN.search(code) or WRITE_ALL.match(code):
            return True
    return False


def check(path):
    problems = []
    name = path.name
    preamble, jobs = parse(path)
    on_tags = any(re.match(r'^\s+tags:', line) for _, line in preamble)

    def report(n, message):
        problems.append(f'{name}:{n}: {message}')

    everything = list(preamble)
    for job in jobs.values():
        everything += job['head']
        for step in job['steps']:
            everything += step

    # 1. Pinned actions.
    for n, line in everything:
        match = USES.match(line)
        if match:
            ref = match.group(1)
            if not (PINNED.match(ref) or ref.startswith('./')):
                report(n, f'action not pinned to a full commit SHA: {ref}')

    # 4. Key material only in a step's env.
    def key_refs(lines):
        for n, line in lines:
            for secret in SECRET.findall(line):
                if secret in KEY_MATERIAL and not re.search(EXISTENCE.format(secret), line):
                    yield n, secret

    for n, secret in key_refs(preamble):
        report(n, f'secrets.{secret} is set for the whole workflow; set it in the env of the step that uses it')
    for job_name, job in jobs.items():
        for n, secret in key_refs(job['head']):
            report(n, f'secrets.{secret} is set for all of job {job_name}; set it in the env of the step that uses it')

    preamble_oidc = grants_oidc(preamble)

    for job_name, job in jobs.items():
        lines = job['head'] + [line for step in job['steps'] for line in step]
        holds_keys = any(True for _ in key_refs(lines))
        has_job_perms = any(PERMISSIONS_KEY.match(line) for _, line in job['head'])
        oidc = grants_oidc(job['head']) if has_job_perms else preamble_oidc
        for step in job['steps']:
            ref = uses_of(step)
            first = step[0][0]
            # 6. Only GitHub's own actions beside the keys.
            if holds_keys and ref and not ref.startswith('./') and not KEY_JOB_ACTION.match(ref):
                report(first, f'{job_name} holds signing key material and runs {ref.split("@")[0]}; run it in a job without the keys')
            # 7. Artifacts by ID where keys or an OIDC token are.
            if (holds_keys or oidc) and ref.startswith('actions/download-artifact@'):
                inputs = with_inputs(step)
                if not inputs.get('artifact-ids') or inputs.keys() & {'name', 'pattern'}:
                    report(first, f'{job_name} takes an artifact by name or pattern; take it by its ID (artifact-ids)')
            # 8. docker run images pinned by digest.
            values = {}
            for n, command in shell_commands(step):
                match = ASSIGNMENT.match(command)
                if match:
                    values[match.group(1)] = match.group(2).strip()
                image = run_image(command)
                if image is not None:
                    problem = unpinned_image(image, values)
                    if problem:
                        report(n, f'{job_name} runs {problem}; pin it by digest (name:tag@sha256:...)')

    for job_name, job in jobs.items():
        for step in job['steps']:
            if not uses_of(step).startswith('docker/build-push-action@'):
                continue
            inputs = with_inputs(step)
            target = inputs.get('target', '')
            # 9. A cached image build rebuilds the stage it ships.
            if inputs.get('cache-from'):
                rebuilt = [stage.strip() for stage in inputs.get('no-cache-filters', '').split(',')]
                if not target or target not in rebuilt:
                    report(step[0][0], f'{job_name} builds an image from a layer cache without rebuilding the stage it ships; '
                                       'set `target` and name it in `no-cache-filters` (one line)')
            # 10. One Actions cache scope per image.
            target_name = TEMPLATE.sub(r'\1', target)
            for key in ('cache-from', 'cache-to'):
                value = inputs.get(key, '')
                if 'type=gha' in value and ('scope=' not in value or target_name not in value):
                    report(step[0][0], f'{job_name} {key} uses the Actions cache without a scope named after its target; '
                                       "add one, e.g. format('type=gha,scope={0}', matrix.target)")

    for job_name, job in jobs.items():
        saves_go_cache = False
        for step in job['steps']:
            ref = uses_of(step)
            no_cache = any(re.match(r'^\s+cache:\s*false\s*$', line) for _, line in step)
            first = step[0][0]
            # 2. Tag workflows restore no Actions cache.
            if on_tags and ref.startswith('actions/setup-go@') and not no_cache:
                report(first, f'setup-go in {job_name} restores the Actions cache on a release tag; add `cache: false`')
            if on_tags and ref.startswith('actions/cache'):
                report(first, f'{job_name} uses actions/cache on a release tag')
            if ref.startswith('actions/setup-go@') and not no_cache:
                saves_go_cache = True
            # 5. Docker layer cache only off release tags.
            if on_tags:
                for n, line in step:
                    match = GHA_CACHE.match(line)
                    if match and match.group(2).strip() and TAG_GUARD not in match.group(2):
                        report(n, f'{match.group(1)} in {job_name} also applies on a release tag; guard it with {TAG_GUARD}')
        # 3. No npm package code in a job that saves a Go cache.
        if saves_go_cache:
            for step in job['steps']:
                for n, command in commands(step):
                    if NPM.search(command) and not NPM_OK.search(command):
                        report(n, f'{job_name} saves a Go cache and runs npm package code: use `npm ci --ignore-scripts` or `cache: false`')
    return problems


def main():
    root = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else pathlib.Path(__file__).resolve().parents[1] / 'workflows'
    files = sorted(root.glob('*.yml')) + sorted(root.glob('*.yaml'))
    if not files:
        print(f'no workflows found in {root}', file=sys.stderr)
        return 2
    problems = [problem for path in files for problem in check(path)]
    for problem in problems:
        print(problem, file=sys.stderr)
    if problems:
        print(f'workflow policy: {len(problems)} problem(s) in {len(files)} workflows', file=sys.stderr)
        return 1
    print(f'workflow policy: {len(files)} workflows, every rule holds')
    return 0


if __name__ == '__main__':
    sys.exit(main())
