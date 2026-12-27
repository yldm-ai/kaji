o=.repro/out; rm -rf $o; mkdir -p $o
go test -c -o $o/plain.test . && go test -c -overlay .repro/old.json -o $o/old.test . && go test -c -overlay .repro/new.json -o $o/new.test . && go test -c -race -o $o/race.test . || exit 1
echo "built after ${SECONDS}s"
one() { bin=$1; name=$2; shift 2; ( ./$o/$bin.test -test.parallel 1 -test.timeout 25m "$@" -test.v > $o/$name.txt 2>&1; echo "$name exit $? after ${SECONDS}s: $(grep -c '^--- PASS' $o/$name.txt) passed, $(grep -c '^--- FAIL' $o/$name.txt) failed, $(grep -c '^--- SKIP' $o/$name.txt) skipped" ) & }
t='^TestPlacementIsReported$'
one old old-delayed -test.run "$t" -test.count 3
one new current-delayed -test.run "$t" -test.count 5
one race current-race-a -test.run "$t" -test.count 15
one race current-race-b -test.run "$t" -test.count 15
./$o/plain.test -test.list '^Test' > $o/list
for s in 0 1; do one plain package-$s -test.run "^($(awk -v s=$s 'NR%2==s' $o/list | paste -sd'|' -))\$"; done
wait
grep -A6 -E '^--- FAIL|^panic' $o/*.txt | cut -c1-300
echo "total $(wc -l < $o/list) tests in the package"
