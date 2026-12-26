#!/bin/sh
# Filter: what differs from one run of a transaction case to the next
# for reasons that are not the tools': the temporary directory, the port
# of the file server, the key made for the run and what was signed with
# it, the time, the free space, the speed of a transfer.
exec sed -e 's#/tmp/tmp\.[A-Za-z0-9]*#DIR#g' \
	-e 's/127[._]0[._]0[._]1[:_][0-9]*/HOST/g' \
	-e 's/\([0-9a-f][0-9a-f]:\)\{15\}[0-9a-f][0-9a-f]/FINGERPRINT/g' \
	-e 's/[0-9]\{4\}-[0-9][0-9]-[0-9][0-9] [0-9][0-9]:[0-9][0-9] [A-Z+0-9-]*/DATE/' \
	-e 's/\(Space available on disk: *\).*/\1FREE/' \
	-e 's/[0-9.]*[KMG]*B\/s/RATE/' \
	-e 's/-- stalled --/RATE/' \
	-e 's/ [0-9]*%\]/ PCT%]/' \
	-e 's/\(repodata: \[*\)[0-9]*B/\1SIZE/'
