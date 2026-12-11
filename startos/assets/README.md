# StartOS package assets

Everything in this directory is packed into the s9pk as `assets.squashfs` and mounted
read-only in the service container at `/media/startos/assets`.

Kiln mounts nothing from here: everything it runs is in the image. The directory exists so
the package carries the (empty) assets archive StartOS expects; packing with `--no-assets`
works too, but `start-cli` then warns about a "parsing error" on every build.

Do not confuse it with `/assets` at the repo root, which holds brand artwork and is never
packed.
