#!/bin/sh
echo '{"event":"hcq.ready","protocol":1,"port":52341,"token":"0123456789abcdef0123456789abcdef","queue":"/tmp/q"}'
sleep 1
echo boom >&2
exit 1
