#!/bin/sh
echo noise >&2
echo '{"event":"hcq.ready","protocol":1,"port":52341,"token":"0123456789abcdef0123456789abcdef","queue":"/tmp/q"}'
cat > /dev/null
exit 0
