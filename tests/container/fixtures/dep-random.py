#!/usr/bin/env python3
"""Print a shell script that builds made-up packages in two repositories
and runs a few commands on them in an empty root directory.

    python3 dep-random.py SEED | sh

The same seed gives the same script, so the C tools and the Go tools
are asked the same thing. What the script prints is what the tools
said, their exit statuses, the installed packages after each command
and, at the end, the package database.

The packages (aa, bb, ... and sometimes xbps) depend on, provide,
replace, conflict with and revert each other at random, need and bring
shared libraries, and exist in a newer version in repo2. The commands
install, update, remove (also recursively, orphans, forced), hold,
lock to a repository and change the installation mode, for real and
as a dry run.

Three things are left out on purpose, because xbps 0.60.7 has no
behaviour there that could be compared (doc/divergences.md): a package
asked for that a dependency replaces by a newer one from another
repository, a package that depends on another version of itself, and
a virtual package that the configuration sets twice. So

  - the repositories are always given as repo2, then repo, and repo2
    has the higher version, or one that reverts, and then nothing
    asks for a version of that package;
  - packages are asked for by name, or by a pattern when there is one
    version of them;
  - a package provides virtual packages only, not another package, a
    package that reverts provides none, no version of a package needs
    a virtual package that its other version provides or that
    virtualpkg= gives to it, and a virtual package is asked for only
    when repo is the one repository;
  - a file of xbps.d has one virtualpkg= line.

The packages are built with the C xbps-create and xbps-rindex of the
image whichever tools are under test (REF says where they are), from
files with a fixed date. The installed packages are listed with the C
xbps-query, and the spaces of its columns squeezed: it measures the
longest name on several threads that share the result, and now and
then the columns are too narrow.
"""
import os
import random
import shlex
import sys

VIRT = ["v1", "v2"]
LIBS = ["lib1.so.1", "lib1.so.2", "lib2.so.1"]


def vertuple(v):
    """1.5_1 as (1, 5, 1)."""
    ver, rev = v.split("_")
    return tuple(int(x) for x in ver.split(".")) + (int(rev),)


def satisfied(pattern, pkgvers):
    """Whether one of pkgvers, a list of (name, version), matches the
    pattern; None for a pattern this does not know."""
    for op in (">=", "<", ">", "-"):
        name, sep, ver = pattern.partition(op)
        if not sep:
            continue
        try:
            want = vertuple(ver)
        except ValueError:
            return None
        for n, v in pkgvers:
            if n != name:
                continue
            have = vertuple(v)
            if (op == ">=" and have >= want) or (op == "<" and have < want) or \
                    (op == ">" and have > want) or (op == "-" and have == want):
                return True
        return False
    return None


def scenario(rnd):
    n = rnd.randint(3, 8)
    names = [chr(ord("a") + i) * 2 for i in range(n)]
    if rnd.random() < 0.12:
        names.append("xbps")
    dens = rnd.choice([0.2, 0.5, 1.0])
    # A package that repo2 has in a lower version, which reverts.
    reverted = set(nm for nm in names if rnd.random() < 0.07)
    # The packages that repo2 has too.
    newer = set(nm for nm in names if nm not in reverted and rnd.random() < 0.45)

    def pat(target):
        if target in reverted:
            return target + ">=0"
        r = rnd.random()
        if r < 0.55:
            return target + ">=0"
        if r < 0.65:
            return target + ">=1.0_1"
        if r < 0.75:
            return target + ">=1.5_1"
        if r < 0.82:
            return target + ">=2.0_1"
        if r < 0.90:
            return target + "<2.0_1"
        if r < 0.94:
            return target + "-1.0_1"
        if r < 0.97:
            return target + ">1.0_1"
        return rnd.choice([target + ">=1.0_1<3.0_1", target + "-[0-9]*", target + "-1.*", target])

    def mkpkg(name, ver):
        others = [x for x in names if x != name]
        p = {"name": name, "ver": ver, "D": [], "P": [], "R": [], "C": [], "r": [],
             "sp": [], "sr": [], "preserve": False}
        r = rnd.random()
        k = 3 if r < 0.08 else 2 if r < 0.25 else 1 if r < 0.5 else 0
        for t in rnd.sample(others, min(k, len(others))):
            p["D"].append(pat(t))
        if rnd.random() < 0.20 * dens:
            p["D"].append(pat(rnd.choice(VIRT)))
        if rnd.random() < 0.25 * dens and name not in reverted:
            p["P"].append(rnd.choice(VIRT) + "-" + rnd.choice(["1.0_1", "2.0_1"]))
        if rnd.random() < 0.15 * dens:
            p["R"].append(pat(rnd.choice(others + VIRT)))
        if rnd.random() < 0.12 * dens:
            p["C"].append(pat(rnd.choice(others + VIRT)))
        if rnd.random() < 0.12 * dens:
            p["sp"].append(rnd.choice(LIBS))
        if rnd.random() < 0.12 * dens:
            p["sr"].append(rnd.choice(LIBS))
        if rnd.random() < 0.04:
            p["preserve"] = True
        return p

    repo1, repo2 = [], []
    for nm in names:
        if rnd.random() < 0.92:
            repo1.append(mkpkg(nm, rnd.choice(["1.0_1", "1.0_1", "1.0_1", "1.5_1", "2.0_1"])))
        if nm in newer:
            repo2.append(mkpkg(nm, rnd.choice(["2.0_2", "3.0_1", "3.0_1"])))
        elif nm in reverted:
            p = mkpkg(nm, "0.5_1")
            p["r"] = rnd.sample(["1.0_1", "1.5_1", "2.0_1", "3.0_1"], rnd.randint(1, 3))
            repo2.append(p)
    if not repo1:
        repo1.append(mkpkg(names[0], "1.0_1"))
    # Most of the time repo is a repository whose packages can be
    # installed: what they need is there, and few conflict.
    sound = rnd.random() < 0.7
    if sound:
        there = [(p["name"], p["ver"]) for p in repo1]
        there += [tuple(v.rsplit("-", 1)) for p in repo1 for v in p["P"]]
        libs = [x for p in repo1 for x in p["sp"]]
        for p in repo1:
            p["D"] = [x for x in p["D"] if satisfied(x.replace(">=0", ">=0.0_0"), there)]
            p["sr"] = [x for x in p["sr"] if x in libs]
            if rnd.random() < 0.7:
                p["C"] = []
            if rnd.random() < 0.5:
                p["R"] = []
    # No version of a package needs a virtual package that the other
    # version of it provides.
    for p in repo1 + repo2:
        for q in repo1 + repo2:
            if p["name"] == q["name"] and p is not q:
                gives = [v.split("-")[0] for v in q["P"]]
                p["D"] = [x for x in p["D"] if x[:2] not in gives]
    both = newer | reverted

    out = ["d=$(mktemp -d); cd $d || exit 1; mkdir -p repo repo2 root"]

    def emit(repo, p):
        a = ["-n", "%s-%s" % (p["name"], p["ver"])]
        for flag, key in (("-D", "D"), ("-P", "P"), ("-R", "R"), ("-C", "C"), ("-r", "r"),
                          ("--shlib-provides", "sp"), ("--shlib-requires", "sr")):
            if p[key]:
                a += [flag, " ".join(p[key])]
        if p["preserve"]:
            a.append("-p")
        f = "usr/share/%s/file" % p["name"]
        out.append("rm -rf pkg; mkdir -p pkg/%s; echo %s > pkg/%s; find pkg -exec touch -h -d @1700000000 {} +" %
                   (os.path.dirname(f), p["name"] + p["ver"], f))
        out.append("(cd %s && ${REF:-/ref}/xbps-create -q -A noarch -s t %s ../pkg)" %
                   (repo, " ".join(shlex.quote(x) for x in a)))

    for p in repo1:
        emit("repo", p)
    for p in repo2:
        emit("repo2", p)
    out.append("rm -rf pkg")
    out.append("(cd repo && ${REF:-/ref}/xbps-rindex -a $PWD/*.xbps >/dev/null 2>&1)")
    if repo2:
        out.append("(cd repo2 && ${REF:-/ref}/xbps-rindex -a $PWD/*.xbps >/dev/null 2>&1)")

    r1 = "-R $d/repo"
    r2 = "-R $d/repo2 -R $d/repo" if repo2 else r1
    wide = names + VIRT + ["nosuch"]

    def pick(k=None, anything=False, repos=None):
        k = k or rnd.choice([1, 1, 1, 2, 2, 3])
        pool = names
        if anything:
            # A virtual package may be found in repo alone, in the
            # lower version of what provides it.
            pool = wide if repos == r1 else names + ["nosuch"]
        return rnd.sample(pool, min(k, len(pool)))

    def spec(nm):
        r = rnd.random()
        if r < 0.85 or nm in both:
            return nm
        if r < 0.90:
            return shlex.quote(nm + ">=1.5_1")
        if r < 0.95:
            return nm + "-1.0_1"
        return shlex.quote(nm + "<2.0_1")

    def step(cmd, show=True):
        out.append("echo '+ %s'" % cmd.replace("'", '"'))
        out.append(cmd + "; echo rc=$?")
        if show:
            out.append("${REF:-/ref}/xbps-query -r root -l | tr -s ' '; ${REF:-/ref}/xbps-query -r root -m | sed 's/^/m /'")

    if rnd.random() < 0.3:
        conf = []
        r = rnd.random()
        if r < 0.35:
            # The provider is not a package that needs the virtual
            # package: it would depend on itself.
            v = rnd.choice(VIRT + ["v1-1.0_1", "v2-2.0_1"])
            able = [nm for nm in names
                    if not any(p["name"] == nm and x[:2] == v[:2] for p in repo1 + repo2 for x in p["D"])]
            if able:
                conf.append("virtualpkg=%s:%s" % (v, rnd.choice(able)))
        elif r < 0.6:
            conf.append("ignorepkg=%s" % rnd.choice(names + VIRT))
        elif r < 0.85:
            conf.append("bestmatching=true")
        else:
            conf.append("preserve=/usr/share/%s/file" % rnd.choice(names))
        if conf:
            out.append("mkdir -p root/etc/xbps.d; echo %s > root/etc/xbps.d/z.conf; cat root/etc/xbps.d/z.conf" %
                       shlex.quote(conf[0]))

    if sound:
        for nm in rnd.sample(names, rnd.randint(1, min(4, len(names)))):
            step("xbps-install -r root %s -y%s %s 2>&1 | tail -n 2" % (r1, rnd.choice(["", "", "A"]), nm), show=False)
        out.append("${REF:-/ref}/xbps-query -r root -l | tr -s ' '; ${REF:-/ref}/xbps-query -r root -m | sed 's/^/m /'")
    elif rnd.random() < 0.8:
        step("xbps-install -r root %s -y %s" % (r1, " ".join(pick(rnd.choice([1, 2, 2, 3, 4])))))
        if rnd.random() < 0.3:
            step("xbps-install -r root %s -yA %s" % (r1, " ".join(pick())))
    else:
        step("xbps-install -r root %s -y %s" % (r2, " ".join(pick(rnd.choice([1, 2, 3])))))
    for _ in range(rnd.randint(2, 5)):
        r = rnd.random()
        if r < 0.10:
            m = rnd.choice(["hold", "repolock", "auto", "manual", "unhold", "repounlock"])
            step("xbps-pkgdb -r root -m %s %s" % (m, " ".join(pick())), show=False)
        elif r < 0.22:
            step("xbps-install -r root %s -un" % r2, show=False)
            step("xbps-install -r root %s -uy" % r2)
        elif r < 0.30:
            fl = rnd.choice(["-uy", "-un", "-ufy", "-uyI"])
            step("xbps-install -r root %s %s %s" % (r2, fl, " ".join(spec(x) for x in pick(anything=True, repos=r2))))
        elif r < 0.55:
            fl = rnd.choice(["-y", "-y", "-n", "-n", "-fy", "-fn", "-yA", "-yI", "-ffy", "-yD", "-nD",
                             "-yU", "-nU", "-yv"])
            if rnd.random() < 0.5:
                step("xbps-install -r root %s -n %s" % (r2, " ".join(spec(x) for x in pick(anything=True, repos=r2))),
                     show=False)
            repos = rnd.choice([r1, r2, r2])
            step("xbps-install -r root %s %s %s" % (repos, fl,
                                                   " ".join(spec(x) for x in pick(anything=True, repos=repos))))
        elif r < 0.80:
            fl = rnd.choice(["-y", "-n", "-Ry", "-Rn", "-Fy", "-Fn", "-RFy", "-RFn", "-fy", "-Roy", "-Ron", "-FfRy"])
            tg = " ".join(pick(anything=rnd.random() < 0.3, repos=r1))
            if "y" in fl and rnd.random() < 0.6:
                step("xbps-remove -r root %s %s" % (fl.replace("y", "n"), tg), show=False)
            step("xbps-remove -r root %s %s" % (fl, tg))
        elif r < 0.88:
            step("xbps-remove -r root -on", show=False)
            step("xbps-remove -r root -oy")
        elif r < 0.92:
            nm = rnd.choice(names + VIRT)
            step("xbps-query -r root %s -x %s; xbps-query -r root %s --fulldeptree -x %s; xbps-query -r root %s -X %s" %
                 (r2, nm, r2, nm, r2, rnd.choice(names + VIRT)), show=False)
        elif r < 0.97:
            step("xbps-query -r root -O; xbps-query -r root -X %s; xbps-query -r root -x %s; xbps-query -r root --fulldeptree -x %s" %
                 (rnd.choice(names), rnd.choice(names), rnd.choice(names)), show=False)
        else:
            # What it reports comes from several threads in the C tool,
            # in no fixed order and at times one line inside another.
            step("xbps-pkgdb -r root -a >/dev/null 2>&1", show=False)
    out.append("echo == pkgdb; cat root/var/db/xbps/pkgdb-0.38.plist 2>&1")
    out.append("cd /; rm -rf $d")
    return "\n".join(out) + "\n"


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("usage: dep-random.py SEED")
    sys.stdout.write(scenario(random.Random("dep-random " + sys.argv[1])))
