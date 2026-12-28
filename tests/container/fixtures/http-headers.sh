#!/bin/sh
# http-headers.sh [tls|cn|chain [noca|rsa1024|signonly]|socks]: start fixtures/http-headers.py in
# a new directory that has a file named "file", and print the directory.
# Its URL is in its file "url", the requests go to its file "log".
# With "tls" it is an https one, and there are self-signed certificates
# with their keys: server.pem, of 127.0.0.1, also as hashed/HASH.0, and
# client.pem, also apart in client.crt and client.key. With "cn" the
# same, and the certificates name 127.0.0.1 as their subject only, with
# no subjectAltName. With "chain" the
# server's is of an intermediate authority of root.crt instead, and
# there are revocation lists: root.crl and inter.crl of the two, inter-
# revoked.crl with the server's certificate, root-revoked.crl with the
# intermediate's, inter-expired.crl and inter-future.crl; forged-
# new.crl and forged-old.crl are of another key. A second word makes
# the server's certificate one that is refused: "noca" one issued by
# mid.crt, which root.crt issued and which is no authority's, "rsa1024"
# one with a key of 1024 bits, "signonly" one whose keyUsage is
# keyCertSign and nothing else. With "socks" it is http, and there is fixtures/socks5.py for it, with its port in
# the file "socks".
set -e
d=$(mktemp -d)
cd "$d"
echo data > file
scheme=http tls=
if [ "$1" = tls ] || [ "$1" = chain ] || [ "$1" = cn ]; then
	scheme=https tls=1
	for n in server client; do
		if [ "$1" = cn ]; then
			openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 30 \
				-subj "/O=$n/CN=127.0.0.1" -keyout $n.key -out $n.crt 2>/dev/null
		else
			openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 30 \
				-subj "/CN=$n" -addext subjectAltName=IP:127.0.0.1 -keyout $n.key -out $n.crt 2>/dev/null
		fi
		cat $n.crt $n.key > $n.pem
	done
	mkdir hashed
	cp server.crt "hashed/$(openssl x509 -noout -hash -in server.crt).0"
	export SSL_CA_CERT_FILE="$d/server.crt"
fi
if [ "$1" = chain ]; then
	key="-newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes"
	openssl req -x509 $key -days 30 -subj /CN=root -keyout root.key -out root.crt
	issue() { # NAME SERIAL ISSUER EXTENSION
		openssl req $key -subj "/CN=$1" -keyout "$1.key" -out "$1.csr"
		echo "$4" > ext
		openssl x509 -req -in "$1.csr" -days 30 -set_serial "$2" -CA "$3.crt" -CAkey "$3.key" -extfile ext -out "$1.crt"
	}
	issue inter 2 root basicConstraints=critical,CA:TRUE
	issue server 3 inter subjectAltName=IP:127.0.0.1
	cat server.crt inter.crt server.key > server.pem
	san=subjectAltName=IP:127.0.0.1
	case "$2" in
	noca)
		issue mid 4 root $san
		issue server 5 mid $san
		cat server.crt mid.crt server.key > server.pem ;;
	rsa1024)
		key="-newkey rsa:1024 -nodes" issue server 6 inter $san
		cat server.crt inter.crt server.key > server.pem ;;
	signonly)
		issue server 7 inter "$(printf '%s\nkeyUsage=critical,keyCertSign' $san)"
		cat server.crt inter.crt server.key > server.pem ;;
	esac
	printf '[ca]\ndefault_ca=c\n[c]\ndatabase=index\ndefault_md=sha256\n' > ca.cnf
	crl() { # NAME ISSUER REVOKED FROM TO
		if [ -n "$3" ]; then printf 'R\t400101000000Z\t260101000000Z\t%s\tunknown\t/CN=x\n' "$3"; fi > index
		openssl ca -gencrl -config ca.cnf -cert "$2.crt" -keyfile "$2.key" -crl_lastupdate "$4" -crl_nextupdate "$5" -out "$1.crl"
	}
	crl root root "" 20260101000000Z 20400101000000Z
	crl root-revoked root 02 20260101000000Z 20400101000000Z
	crl inter inter "" 20260101000000Z 20400101000000Z
	crl inter-revoked inter 03 20260101000000Z 20400101000000Z
	crl inter-expired inter "" 20250101000000Z 20260101000000Z
	crl inter-future inter "" 20390101000000Z 20400101000000Z
	# The name of the intermediate, and another key.
	openssl req -x509 $key -days 30 -subj /CN=inter -keyout forger.key -out forger.crt
	crl forged-new forger 03 20260601000000Z 20400101000000Z
	crl forged-old forger "" 20250601000000Z 20400101000000Z
	export SSL_CA_CERT_FILE="$d/root.crt"
fi 2>/dev/null
# A port of its own for every call: the servers are left running.
port=$(($(cat /tmp/txn-port 2>/dev/null || echo 18000) + 1))
echo $port > /tmp/txn-port
python3 /ct/fixtures/http-headers.py "$port" "$d/log" ${tls:+tls} >/dev/null 2>&1 &
n=0
# Not to /dev/null: see txn-remote.sh. Any certificate will do here,
# one that a case is about being refused too.
while ! SSL_NO_VERIFY_PEER=1 /ref/xbps-fetch -o "$d/probe" "$scheme://127.0.0.1:$port/file" >/dev/null 2>&1; do
    n=$((n + 1)); [ $n -lt 100 ] || exit 1
    sleep 0.1
done
rm -f probe
: > log
echo "$scheme://127.0.0.1:$port" > url
if [ "$1" = socks ]; then
    python3 /ct/fixtures/socks5.py "$d" >/dev/null 2>&1 &
    while ! [ -s socks ]; do sleep 0.1; done
fi
echo "$d"
