---
title: Add a database
description: Run PostgreSQL, Redis, MySQL and other services inside a project's machine, and reach them on localhost.
---

vmgen can run databases and similar servers inside a project's machine. They start with the machine, and each project has its own,
so two projects never share one by accident.

## Add it to a new machine

If your project has a compose file, `vmgen up` finds the databases in it and puts them in its plan. Otherwise name them:

```sh
vmgen new . --with node --service postgres
```

The first service in a machine takes a minute or two, because it installs what runs services and downloads the image. After that
it comes up with the machine.

## Add it to a machine you have

If the project has a `vmgen.yaml`, add a line there and run `vmgen apply`:

```yaml title="vmgen.yaml"
services: [postgres, redis]
```

If it does not:

```sh
vmgen set web --service postgres,redis
```

## Connect to it

It is on `localhost` at its usual port, for your code inside the machine and for programs on your computer:

| Service | Connect with |
| --- | --- |
| `postgres` | `postgres://postgres:dev@localhost:5432/postgres` |
| `mysql`, `mariadb` | user `root`, password `dev`, port 3306 |
| `redis` | `redis://localhost:6379` |
| `mongodb` | `mongodb://localhost:27017` |

The others, such as RabbitMQ, Mailpit and S3 storage, are in the [list of services](/vmgen/reference/presets/#services).

To hand the address to your program, set a variable:

```yaml title="vmgen.yaml"
services: [postgres]
env:
  DATABASE_URL: postgres://postgres:dev@localhost:5432/postgres
```

:::note
If port 5432 is already taken on your computer, for example by another project's machine, the service appears on the next free port
there. `vmgen ls` shows it as `5432>5433`. Inside the machine it is always 5432, so your code does not change.
:::

## Open a database shell

The machine has no `psql` of its own, but the service does:

```sh
vmgen shell web
podman exec -it postgres psql -U postgres
```

A service's container has the same name as the service.

## Where the data is

The data is on the machine's disk. It stays when the machine stops or restarts, and when you take the service out. It is gone when you
delete the machine with `vmgen rm`. NATS is the exception: it keeps nothing.

Before a risky migration, [take a snapshot](/vmgen/guides/snapshots/).

## Take it out

Remove it from `vmgen.yaml` and run `vmgen apply`, or without that file:

```sh
vmgen set web --without redis
```

## Use a database that runs on your computer

A machine cannot reach your computer's `localhost` unless you allow the port:

```sh
vmgen allow web 5432
```

It is then on `localhost:5432` inside the machine too. `vmgen allow web --remove 5432` takes it back within about two seconds. A
connection that is already open stays open until it closes; `vmgen stop web` cuts it at once.

## What to know

- The passwords are fixed and simple. They are meant for development only.
- A running service does not keep the machine awake. For one that should stay up, turn the idle stop off: `vmgen set web --idle 0`.
- Services are containers run by Podman. Docker itself does not work inside a machine.
- vmgen uses its own version, user and password, whatever your compose file says. `vmgen up` tells you what the file had.
