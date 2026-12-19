#!/usr/bin/env python3
"""Tests for check-image-pins.py, run by CI next to it."""
import importlib.util
import pathlib
import tempfile
import textwrap
import unittest

HERE = pathlib.Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location('pins', HERE / 'check-image-pins.py')
pins = importlib.util.module_from_spec(spec)
spec.loader.exec_module(pins)

A = 'a' * 64
B = 'b' * 64
NGINX = f'nginx:1.30.9-alpine@sha256:{A}'


class ImagePins(unittest.TestCase):
    def tree(self, files):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = pathlib.Path(tmp.name)
        for name, text in files.items():
            path = root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(textwrap.dedent(text))
        return root

    def every_place(self, dockerfile, compose, example, workflow):
        return self.tree({
            'Dockerfile': f'ARG NGINX_IMAGE={dockerfile}\nFROM ${{NGINX_IMAGE}} AS frontend\n',
            'deploy/docker-compose.prod.yml': f"""\
                services:
                  frontend:
                    build:
                      args:
                        NGINX_IMAGE: ${{NGINX_IMAGE:-{compose}}}
                """,
            'deploy/.env.example': f'# NGINX_IMAGE={example}\n',
            '.github/workflows/ci.yml': f"""\
                jobs:
                  config:
                    steps:
                      - run: |
                          image='{workflow}'
                          docker run --rm "$image" nginx -t
                """,
        })

    def test_one_pin_everywhere_passes(self):
        root = self.every_place(NGINX, NGINX, NGINX, NGINX)
        self.assertEqual(pins.problems(root), [])
        places = pins.pins(root)['nginx'][NGINX]
        self.assertEqual(len(places), 4, places)

    def test_another_version_in_one_place_fails(self):
        # The drift this check was written for: the Dockerfile moved on, the
        # Compose default and the configuration check did not.
        old = f'nginx:1.27.5-alpine@sha256:{B}'
        root = self.every_place(NGINX, old, NGINX, old)
        [problem] = pins.problems(root)
        self.assertIn('nginx is pinned 2 ways', problem)
        self.assertIn(old, problem)
        self.assertIn('deploy/docker-compose.prod.yml:5', problem)
        self.assertIn('.github/workflows/ci.yml:5', problem)
        self.assertIn('Dockerfile:1', problem)

    def test_same_digest_under_another_tag_fails(self):
        # The tag is what a reader trusts the digest to be; it has to agree too.
        root = self.every_place(NGINX, f'nginx:1.30-alpine@sha256:{A}', NGINX, NGINX)
        self.assertEqual(len(pins.problems(root)), 1)

    def test_same_tag_under_another_digest_fails(self):
        root = self.every_place(NGINX, NGINX, f'nginx:1.30.9-alpine@sha256:{B}', NGINX)
        self.assertEqual(len(pins.problems(root)), 1)

    def test_compose_default_keeps_its_repository_name(self):
        # `${X:-ref}`: the hyphen belongs to Compose, not to the image name.
        root = self.tree({'deploy/docker-compose.prod.yml': f'image: ${{NGINX_IMAGE:-{NGINX}}}\n'})
        self.assertEqual(set(pins.pins(root)), {'nginx'})

    def test_repositories_are_told_apart_by_full_name(self):
        root = self.tree({
            'Dockerfile': textwrap.dedent(f"""\
                ARG GO_IMAGE=golang:1.26.12-alpine@sha256:{A}
                ARG ALPINE_IMAGE=alpine:3.24.1@sha256:{B}
                """),
            'deploy/docker-compose.images.yml': textwrap.dedent(f"""\
                image: ghcr.io/one/server:1.0@sha256:{A}
                image: ghcr.io/two/server:2.0@sha256:{B}
                """),
        })
        self.assertEqual(pins.problems(root), [])
        self.assertEqual(
            set(pins.pins(root)),
            {'golang', 'alpine', 'ghcr.io/one/server', 'ghcr.io/two/server'},
        )

    def test_history_and_references_without_a_digest_are_not_pins(self):
        root = self.tree({
            'Dockerfile': f'ARG NGINX_IMAGE={NGINX}\n',
            'CHANGELOG.md': f'- moved from nginx:1.27.5-alpine@sha256:{B}\n',
            'docs/02-getting-started.md': f'nginx:1.27.5-alpine@sha256:{B}\n',
            'openrmm/node_modules/x/Dockerfile': f'FROM nginx:1.0-alpine@sha256:{B}\n',
            'docker-compose.yml': 'image: nginx:1.27-alpine\n',
        })
        self.assertEqual(pins.problems(root), [])
        self.assertEqual(list(pins.pins(root)['nginx']), [NGINX])

    def test_this_repository_pins_each_image_one_way(self):
        self.assertEqual(pins.problems(HERE.parents[1]), [])


if __name__ == '__main__':
    unittest.main()
