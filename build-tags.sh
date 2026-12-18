#!/usr/bin/env bash
# Prints the -tags value for a feature-trimmed winpod build, resolved against
# the pinned tailscale.com version. winpod is a headless tsnet node, so the
# keep-list is what Funnel and tailnet serving actually use:
#   serve         Funnel listener
#   acme          lc.CertPair for tailnet-mode TLS
#   dns           MagicDNS / DNS config
#   useproxy      system proxy detection for reaching Tailscale
#   nattraversal  direct peer connectivity (pulls udptransport)
#   portmapper    NAT-PMP/PCP/UPnP mapping
#   syspolicy     MDM policy handling on managed Windows PCs
#   cachenetmap   faster re-Up() via cached netmap
#   health        health warnings consumed by the watchdog/status
#   bakedroots    bundled Let's Encrypt roots as TLS fallback
#   oauthkey      TS_CLIENT_SECRET auth, matching tsnet's env handling
#   ipnbus        watch-ipn-bus localapi endpoint - tsnet.Up and the
#                 watchdog both call lc.WatchIPNBus; omitting it makes
#                 every start fail with "tsnet.Up: 404 Not Found"
#   peerapiserver Funnel ingress traffic lands on the peerapi listener
#                 (HandleIngressTCPConn); omitting it leaves the node
#                 online but unreachable from the ingresses
#                 (both hidden tsnet requirements upstream's TSNetMin misses)
# Everything else (taildrop, drive, ssh, webclient, log upload, tailnet
# lock, OS routing, peerapi client, ...) is dropped to keep the binary small.
set -euo pipefail

go run tailscale.com/cmd/featuretags --min --tsnet \
  --add=serve,acme,dns,useproxy,nattraversal,portmapper,syspolicy,cachenetmap,health,bakedroots,oauthkey,ipnbus,peerapiserver
