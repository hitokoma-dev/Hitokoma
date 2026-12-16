#!/bin/sh
# Shows the preview's network block holding for addresses beyond this machine, and for DNS:
# internal/look's TestTheBlockHoldsForOutsideAddresses, in a network namespace of its own,
# whose one network is a dummy interface carrying 203.0.113.7 (an address in the
# documentation range) and 203.0.113.53, with the test as the namespace's DNS server. A
# network that isn't loopback is needed for Chrome's WebRTC to send anything at all. Chrome
# without the block must reach both, or the test fails; with it, nothing may.
#
# It needs sudo to make the namespace, then runs the test as you. Linux only.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d /tmp/hk-netns-XXXXXX)
trap 'rm -rf "$work"' EXIT
chmod 755 "$work"
${GO:-go} test -c -o "$work/look.test" ./internal/look
echo "nameserver 203.0.113.53" > "$work/resolv.conf"
# Names are looked up by DNS alone: a resolver reached over a Unix socket, such as
# systemd-resolved's, would answer from outside the namespace.
printf 'passwd: files\ngroup: files\nhosts: files dns\n' > "$work/nsswitch.conf"
user=$(id -u)
group=$(id -g)
sudo unshare --net --mount sh -eu -c "
  ip link set lo up
  ip link add hk0 type dummy
  ip link set hk0 up
  ip addr add 203.0.113.7/32 dev hk0
  ip addr add 203.0.113.53/32 dev hk0
  # Ports under 1024 for the test's DNS server, in this namespace alone.
  sysctl -qw net.ipv4.ip_unprivileged_port_start=0
  mount --bind '$work/resolv.conf' /etc/resolv.conf
  mount --bind '$work/nsswitch.conf' /etc/nsswitch.conf
  cd '$work'
  exec setpriv --reuid=$user --regid=$group --init-groups \
    env -i PATH='$PATH' HOME='$work' HITOKOMA_NETNS=1 HITOKOMA_PREVIEW_TESTS=required \
    ${HITOKOMA_CHROME:+HITOKOMA_CHROME='$HITOKOMA_CHROME'} \
    ./look.test -test.run 'TestTheBlockHoldsForOutsideAddresses' -test.v
"
