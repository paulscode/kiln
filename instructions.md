# Kiln

Kiln only builds for this server's own CPU architecture. To build for another architecture natively, install Kiln on a server of that architecture too and add both to the same builder.

## Documentation

- [Kiln on GitHub](https://github.com/paulscode/kiln#readme) — how it works, the `kiln` helper, the security model and troubleshooting
- [Docker Buildx builders](https://docs.docker.com/build/builders/) — how builders, nodes and the remote driver work on your workstation

## What you get on StartOS

- **Dashboard** — running builds with live logs, build history, cache and disk usage, the workstations allowed to build, and the limits builds run under.
- **Build Port** — where your workstations send builds. It is not a web page: `docker buildx` connects to it, and every connection must present a certificate issued in the dashboard.
- **Actions**
  - **Dashboard Password** — shows the password for signing in to the dashboard.
  - **Reset Dashboard Password** — replaces it with a new random one. Running builds are not interrupted.

## Getting set up

1. Run the **Dashboard Password** task and save the password in a password manager.
2. Open the **Dashboard** and sign in.
3. In the dashboard, add a client for your workstation and give it a name you will recognize later, such as the workstation's name.
4. Copy the command the dashboard shows and run it in a terminal on that workstation. It needs Docker with Buildx, `curl` and `openssl`. The command creates the workstation's private key there, has this server sign its certificate, and adds this server to a Buildx builder named `kiln`.
5. Build with that builder:

   ```sh
   docker buildx build --builder kiln --platform linux/arm64 .
   ```

   Use the platform of this server (`linux/amd64`, `linux/arm64` or `linux/riscv64`). The build runs here; its output streams back to your workstation.

The command expires after a few minutes and works once. If it has expired, create a new one from the same client in the dashboard.

## Using Kiln

### Building StartOS packages

`start-cli s9pk pack` builds its images with `docker buildx`, on whichever builder is selected. Select the `kiln` builder for one command:

```sh
BUILDX_BUILDER=kiln make
```

or for everything in that terminal with `export BUILDX_BUILDER=kiln`. Nothing in your project changes.

### Building every architecture natively

A Buildx builder can hold several servers and sends each platform to the one that builds it natively. Install Kiln on one server of each architecture you build for, then add a client on each server's dashboard and choose to add it to your existing `kiln` builder rather than create a new one.

Your workstation can join the same builder for its own architecture; the dashboard's setup command has an option for that.

### Addresses

Use one of this server's IP addresses when you connect a workstation. Buildx cannot look up `.local` names, even on a computer where they work in a browser. Give the server a fixed address in your router so the builder keeps working; if the address does change, run the setup command again with the new one.

### Pausing builds and limiting what they use

Builds share this server with your other services. In the dashboard you can:

- **Pause** — no new builds are accepted until you resume. You can also freeze running builds where they are; nothing is lost, and a frozen build carries on when you resume.
- **Limit CPU and memory** — set how much of the server builds may use. Changes apply at once, including to builds already running. A build that needs more memory than you allow fails; it never takes memory from another service.
- **Taking turns with other heavy work** — by default builds may use whatever memory is free, apart from a small safety margin for the system. When another service needs it (a language model loading, say), builds give way, and new builds wait with a "busy" message until the memory is free again; StartOS shows this as **Builds are on hold**. Nothing is set aside while either is idle. To let builds run regardless, set a fixed memory cap in **Settings**.

### Storage

The build cache is what makes the second build of a project fast. It lives on its own volume and can grow large. The dashboard shows what is using the space, lets you remove what is no longer needed, and lets you set how big the cache may grow and how much of the disk must stay free. When free space runs low, Kiln stops accepting builds rather than fill the disk your other services use.

### Removing a workstation

Revoke the workstation's client in the dashboard. Its certificate stops working at once, including for a build that is running. Other workstations are not affected.

### Backups

A StartOS backup of Kiln saves its settings, its certificate authority, the list of workstations and the build history, so a restored Kiln still trusts every workstation you connected. The build cache is not backed up; it refills as you build.

## Security

A build runs whatever its Dockerfile says, on this server, inside Kiln's own container. Give a client only to a workstation you trust, as you would an SSH key, and revoke it when that workstation no longer needs it.

All workstations share one build engine and its cache. Each can see the others' builds, including their build arguments, though not take them over. Build anything you sign or publish on a node only you use.

Keep the Build Port on your local network. Do not enable a public address for it unless you have a reason to and understand that anyone holding a client certificate could then build on this server from anywhere.

## Limitations

- Build steps cannot use `ping` (they have no raw sockets); `curl` and `nc` work.

- Kiln on riscv64 has not yet been run on real hardware. If you try it, please report what you find at <https://github.com/paulscode/kiln/issues>.
