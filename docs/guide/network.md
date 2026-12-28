# Network simulator

sumi carries a small network lab built on one link model, run on two clocks:

- **`sumi sim`** runs the model on a **fake clock**. The real `net/http` server and client talk over an in-memory network inside a `testing/synctest` bubble. Minutes of transfer take milliseconds, and the same inputs and seed give the same answer on every machine.
- **`sumi tunnel`** runs the same model on the **wall clock**, as a TCP forwarder that shapes and meters real traffic.
- **The Network pane** in the workbench puts both behind a form, charts them, estimates how long the previewed page takes to load, and compares that estimate with a measured load.

[Concepts](concepts.md#the-link-model) describes the model itself: latency, a shared bottleneck, and a per-connection window.

## sumi sim

```sh
sumi sim
```

```text
link      10 Mbit/s · 50ms one-way · window 256 KiB · 1 client(s) × 10 MiB
estimate  8.489s until the last client finished
moved     10.0 MiB
cost      real 4ms · cpu 5ms · alloc 0.2 MiB · peak RSS 9.9 MiB
```

### Reading the report

| Line | Says |
|---|---|
| `link` | the link toward the client: rate, one-way latency, window, jitter and loss if any, and the clients and their size |
| `via` | each further hop toward the server, one line per `-hop` |
| `seed` | the seed, shown whenever jitter or loss makes it matter |
| `estimate` | fake-clock time until the last client had every byte |
| `clients` | with several clients, the first, median and last to finish |
| `moved` | bytes delivered in all |
| `cost` | what the estimate cost on this machine: wall time, CPU time, bytes allocated, peak memory |

The estimate is HTTP transfer time: request, headers and body, over the modeled link. It leaves out DNS, TLS, TCP slow start and congestion control, and the server's own think time.

### Flags

| Flag | Default | Meaning |
|---|---|---|
| `-mbit` | 10 | bottleneck rate in Mbit/s, each way; 0 means unlimited |
| `-latency` | 50ms | one-way latency |
| `-window` | 256 | per-connection window, KiB |
| `-clients` | 1 | clients sharing the link at once |
| `-mib` | 10 | MiB per client; fractions work: `-mib 0.25` is 256 KiB |
| `-jitter` | 0 | up to this much extra one-way delay per frame, at random |
| `-loss` | 0 | percent of frames lost and sent again |
| `-seed` | 1 | seeds jitter and loss |
| `-hop spec` | | another link toward the server; repeatable |

A hop spec is `mbit=N,latency=D[,window=KiB][,jitter=D][,loss=%]`.

## Examples

### Clients sharing a link

Eight people, 2 MiB each, through one 4 Mbit/s link 80 ms away. They share the bottleneck, so they all finish late, and close together:

```sh
sumi sim -mbit 4 -latency 80ms -clients 8 -mib 2
```

```text
link      4 Mbit/s · 80ms one-way · window 256 KiB · 8 client(s) × 2 MiB
estimate  33.717s until the last client finished
clients   first 33.487s · median 33.618s · last 33.717s
moved     16.0 MiB
cost      real 9ms · cpu 10ms · alloc 1.1 MiB · peak RSS 12.5 MiB
```

16 MiB at 4 Mbit/s is 33.6 s of pure serialization; the rest is latency and HTTP.

### When the window, not the rate, is the limit

A gigabit link with 100 ms round trips. With a 256 KiB window, a connection can have only 256 KiB in flight per round trip, so it moves at 2.5 MiB/s however fast the link is:

```sh
sumi sim -mbit 1000 -latency 50ms -window 256 -mib 100
sumi sim -mbit 1000 -latency 50ms -window 4096 -mib 100
```

```text
link      1000 Mbit/s · 50ms one-way · window 256 KiB · 1 client(s) × 100 MiB
estimate  40.152s until the last client finished
moved     100.0 MiB
cost      real 41ms · cpu 43ms · alloc 0.7 MiB · peak RSS 11.1 MiB

link      1000 Mbit/s · 50ms one-way · window 4096 KiB · 1 client(s) × 100 MiB
estimate  2.603s until the last client finished
moved     100.0 MiB
cost      real 41ms · cpu 44ms · alloc 4.5 MiB · peak RSS 15.2 MiB
```

Sixteen times the window, fifteen times faster. That is the bandwidth-delay product at work: to fill a link, the window must hold rate × round-trip time.

### Latency alone

`-mbit 0` removes the bottleneck, leaving latency and the window: 1 MiB through a 256 KiB window takes four round trips of 200 ms, plus the request.

```sh
sumi sim -mbit 0 -latency 100ms -mib 1
```

```text
link      0 Mbit/s · 100ms one-way · window 256 KiB · 1 client(s) × 1 MiB
estimate  1s until the last client finished
moved     1.0 MiB
cost      real 1ms · cpu 1ms · alloc 0.4 MiB · peak RSS 10.6 MiB
```

### Jitter, loss and seeds

Jitter and loss come from a seeded random source, so a run is still repeatable: the same seed gives the same estimate, to the microsecond.

```sh
sumi sim -mbit 50 -latency 30ms -jitter 10ms -loss 1 -seed 7 -clients 4 -mib 5
```

```text
link      50 Mbit/s · 30ms one-way · window 256 KiB · jitter 10ms · loss 1% · 4 client(s) × 5 MiB
seed      7 (a loss costs a resend and a round trip; TCP's window cut is not modeled)
estimate  3.454s until the last client finished
clients   first 3.423s · median 3.446s · last 3.454s
moved     20.0 MiB
cost      real 10ms · cpu 11ms · alloc 0.9 MiB · peak RSS 11.8 MiB
```

To see the spread, vary the seed:

```sh
for s in 1 1 2 3; do sumi sim -mbit 50 -latency 30ms -jitter 10ms -loss 1 -seed $s -clients 4 -mib 5 | grep estimate; done
```

```text
estimate  3.465s until the last client finished
estimate  3.465s until the last client finished
estimate  3.451s until the last client finished
estimate  3.465s until the last client finished
```

### Chained hops

A client on fast local Wi-Fi, behind a 20 Mbit/s uplink, reaching a server across a lossy long-haul link. `-hop` adds each link toward the server, and every byte crosses all of them:

```sh
sumi sim -mbit 100 -latency 2ms \
  -hop mbit=20,latency=15ms \
  -hop mbit=200,latency=40ms,loss=0.5 \
  -mib 8
```

```text
link      100 Mbit/s · 2ms one-way · window 256 KiB · 1 client(s) × 8 MiB
via       20 Mbit/s · 15ms one-way · window 256 KiB
via       200 Mbit/s · 40ms one-way · window 256 KiB · loss 0.5%
seed      1 (a loss costs a resend and a round trip; TCP's window cut is not modeled)
estimate  3.584s until the last client finished
moved     8.0 MiB
cost      real 8ms · cpu 8ms · alloc 0.5 MiB · peak RSS 10.2 MiB
```

The 20 Mbit/s hop is the bottleneck: 8 MiB at 20 Mbit/s is 3.4 s.

### Big simulations stay inside the budget

Every byte in flight is real memory, so sim refuses any run whose windows could hold more than 16 MiB at once (clients × window):

```sh
sumi sim -clients 128 -window 256
```

```text
sumi sim: sim: 128 clients × 256 KiB of windows could hold more than 16 MiB in flight; the simulation must fit sumi's 32 MiB budget
```

Within that, it scales: 64 clients moving 256 MiB at 100 Mbit/s, 21.5 s of simulated transfer, take about 130 ms of real time and peak near 22 MiB of memory.

```sh
sumi sim -mbit 100 -latency 20ms -clients 64 -mib 4 | tail -2
```

```text
moved     256.0 MiB
cost      real 129ms · cpu 141ms · alloc 9.1 MiB · peak RSS 22.0 MiB
```

## sumi tunnel

`sumi tunnel -to host:port` listens on `-listen` (default `127.0.0.1:9000`) and forwards every connection to `-to` through the link model, on the wall clock. It takes `-mbit`, `-latency` and `-window`, and every 2 s prints the bytes moved each way. It forwards only to its one `-to`, so it can't be used as an open relay.

```sh
sumi tunnel -listen 127.0.0.1:9009 -to 127.0.0.1:8088 -mbit 4 -latency 40ms
```

```text
tunnel 127.0.0.1:9009 → 127.0.0.1:8088 at 4 Mbit/s, 40ms
up 87 B · down 262351 B
```

That is one request for a 256 KiB file: 87 bytes up, the file and its headers down.

### Estimate, then measure

Put a 256 KiB file behind `sumi serve`, put a tunnel in front of it, and time a real download against the estimate for the same link:

```sh
head -c 262144 /dev/urandom > site/photo.jpg
sumi serve -addr 127.0.0.1:8088 site &
sumi tunnel -listen 127.0.0.1:9009 -to 127.0.0.1:8088 -mbit 4 -latency 40ms &

curl -s -o /dev/null -w '%{time_total}s\n' -H 'Host: 127.0.0.1:8088' http://127.0.0.1:9009/photo.jpg
sumi sim -mbit 4 -latency 40ms -mib 0.25 | grep estimate
```

```text
0.605768s
estimate  605ms until the last client finished
```

The real download through the shaped tunnel took 605.8 ms; the fake clock said 605 ms. Without the header, the request is refused:

```text
$ curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:9009/photo.jpg
403
```

> **Why `-H 'Host: …'`?** `sumi serve` on a loopback address answers only requests that name its own address in `Host`, which is what stops DNS rebinding. A client talking to the tunnel names the tunnel, so it must name the upstream instead. Browsers can't do that. To browse through a tunnel, put the server on a non-loopback address, which turns the check off: the [Docker Compose example](docker.md#a-site-behind-a-simulated-3g-link) does exactly that on a private container network.

## The Network pane

In the workbench, click **Network** at the bottom, or run `Tunnel` on the tag line. The pane has three parts.

![The Network pane folded open under the editor and preview](../assets/img/workbench-network.png)

### Estimate

The same form as `sumi sim`, with presets. **Estimate** prints sim's report and charts throughput over virtual time:

![The estimate for eight clients on a 4 Mbit/s link, with its throughput chart](../assets/img/network-sim.png)

*Eight clients on 4 Mbit/s: after the first round trip the link runs at its 4 Mbit/s until the last byte, about 34 virtual seconds in.*

The charts are drawn by go-echarts from an embedded `echarts.min.js`, under a content security policy that admits only the chart's own script. Nothing is fetched from a CDN.

### Page load

**Estimate page load** takes the page in the preview frame and every file it loaded (its loaded set), and replays those requests through the real preview handler, six connections per host as an HTTP/1.1 browser does, over four presets:

| Profile | Rate | One-way latency |
|---|---|---|
| LAN | 1000 Mbit/s | 1 ms |
| Wi-Fi | 50 Mbit/s | 5 ms |
| 4G | 20 Mbit/s | 40 ms |
| 3G | 1.6 Mbit/s | 150 ms |

It reports transfer time: when the document arrived, and when the last of its files did. It doesn't run scripts or model the browser's parse order.

### Estimate vs. measure

**Estimate vs. measure** also loads the same files through a real loopback tunnel, shaped by the same link, for each profile, and keeps the fastest of three runs:

![Page-load estimates and measured loads for LAN, Wi-Fi, 4G and 3G](../assets/img/network-pageload.png)

*`index.html` and the four files it loaded. On Wi-Fi, 4G and 3G the estimate is within 2% of the measured load. At LAN rates the difference is mostly the host's own CPU, which the fake clock leaves out.*

### Tunnel

**Start** opens a shaped tunnel on 127.0.0.1, by default to the preview origin, with any preset or custom link. Each tunnel gets a live chart of its measured throughput, sampled every second, until you stop it. Requests through it must carry the upstream's `Host`, as described [above](#estimate-then-measure), so time them with `curl -H`.

## From scripts and the tag line

`Sim` takes sim's flags on the tag line, or through `sumi ctl`:

```sh
sumi ctl Sim -mbit 20 -latency 40ms -mib 1
```

```text
link      20 Mbit/s · 40ms one-way · window 256 KiB · 1 client(s) × 1 MiB
estimate  500ms until the last client finished
moved     1.0 MiB
cost      real 1ms · cpu 1ms · alloc 0.2 MiB · peak RSS 9.6 MiB
```

Because the output is plain text and repeatable, an estimate can be a test: run it in CI and fail when a page grows past its budget for 3G.

## Without the experiment

A binary built with `SYNCTEST=0` reports `synctest=false` in `sumi version`. There, `sumi sim` and the pane's estimates exit 1 and say the binary was built without `GOEXPERIMENT=synctest`. `sumi tunnel` and the pane's tunnels still work, since they run on the wall clock.
