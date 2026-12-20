"""Match a mutual-fund row that carries only a scheme NAME (e.g. Groww's MF holdings statement, which has
no ISIN or AMFI code) to the AMFI scheme master (mf_scheme).

mf_scheme.name is the base scheme name ("HDFC Mid Cap Fund"); plan (direct/regular) and option
(growth/idcw/...) are separate columns. A statement name like "HDFC Mid Cap Fund Direct Growth" is split
into the same three parts, then:

1. candidates come from mf_scheme with the same plan and a compatible option (pg_trgm pre-filter, DbLookup);
2. each candidate is scored with the trigram similarity of the normalised names (same algorithm as pg_trgm's
   similarity(); exact normalised names score 1.0), adjusted by AMC (mismatch is a penalty), sub-category
   (small bonus) and NAV (statement value / units against the scheme's latest NAV — separates legacy
   plans that share a name);
3. the best candidate is taken only when it is strong and clearly ahead; otherwise the top 3 go to the
   preview for the user to pick (Go marks such a row 'review').
"""
import re
import unicodedata
from datetime import date
from decimal import Decimal, InvalidOperation

MATCH_MIN = 0.8        # auto-match only at or above this score …
MATCH_MARGIN = 0.08    # … and only when no other scheme is this close
CANDIDATE_MIN = 0.3    # below this a scheme is not worth offering
TOP_N = 3

_PLAN_DIRECT = re.compile(r"\bdirect\b|\bdir\b", re.IGNORECASE)
_PLAN_REGULAR = re.compile(r"\bregular\b|\breg\b", re.IGNORECASE)
_OPT_GROWTH = re.compile(r"\bgrowth\b|\bgr\b", re.IGNORECASE)
_OPT_REINVEST = re.compile(r"\breinvest(ment)?\b|\bre-?investment\b", re.IGNORECASE)
_OPT_IDCW = re.compile(r"\bidcw\b|\bdividend\b|\bdiv\b|\bpayout\b", re.IGNORECASE)
_OPT_BONUS = re.compile(r"\bbonus\b", re.IGNORECASE)

# Words that only carry plan / option / filler, dropped from the base name on both sides.
_DROP = {
    "direct", "regular", "plan", "growth", "option", "options", "opt", "idcw", "payout", "reinvestment",
    "reinvest", "dividend", "div", "fund", "funds", "scheme", "the", "bonus", "dir", "reg", "gr",
}
_GLUE = re.compile(r"\b(small|mid|large|flexi|multi|micro|focused)cap\b")


def parse_plan(name: str | None) -> str | None:
    s = name or ""
    if _PLAN_DIRECT.search(s):
        return "direct"
    if _PLAN_REGULAR.search(s):
        return "regular"
    return None


def parse_option(name: str | None) -> str | None:
    """Option from the words after the plan ("… Direct IDCW"), else from the whole name — so a scheme
    called "… Growth Opportunities Fund Direct IDCW" is IDCW."""
    full = name or ""
    plans = list(re.finditer(r"\b(direct|regular)\b", full, re.IGNORECASE))
    if plans:
        tail = full[plans[-1].end():]
        if (opt := _option_in(tail)) is not None:
            return opt
    return _option_in(full)


def _option_in(s: str) -> str | None:
    if _OPT_GROWTH.search(s):
        return "growth"
    if _OPT_REINVEST.search(s):
        return "idcw_reinvest"
    if _OPT_IDCW.search(s):
        return "idcw"
    if _OPT_BONUS.search(s):
        return "bonus"
    return None


def normalise(name: str | None) -> str:
    """Lowercase base name without punctuation, plan/option words, "Fund"/"Scheme"; FoF spellings unified."""
    s = unicodedata.normalize("NFKD", name or "").encode("ascii", "ignore").decode().lower()
    s = s.replace("&", " and ")
    s = re.sub(r"[^a-z0-9]+", " ", s)
    s = _GLUE.sub(lambda m: m[1] + " cap", s)
    s = re.sub(r"\bfunds? of funds?\b", " fof ", s)
    s = re.sub(r"\bexchange traded\b", " etf ", s)
    words = [w for w in s.split() if w not in _DROP]
    return " ".join(words)


def amc_key(amc: str | None) -> str:
    s = normalise(amc)
    s = re.sub(r"\b(mutual|asset management|company|co|amc|ltd|limited|pvt|private|india)\b", " ", s)
    return " ".join(s.split())


def _trigrams(s: str) -> set[str]:
    out: set[str] = set()
    for w in re.findall(r"[a-z0-9]+", s.lower()):
        p = f"  {w} "
        out.update(p[i:i + 3] for i in range(len(p) - 2))
    return out


def similarity(a: str, b: str) -> float:
    """pg_trgm similarity(): |common trigrams| / |all trigrams| of the two strings."""
    ta, tb = _trigrams(a), _trigrams(b)
    if not ta or not tb:
        return 0.0
    return len(ta & tb) / len(ta | tb)


def _dec(v) -> Decimal | None:
    if v is None or v == "":
        return None
    try:
        d = Decimal(str(v))
    except (InvalidOperation, ValueError):
        return None
    return d if d.is_finite() else None


def score(query: dict, cand: dict) -> float:
    """query: {base, plan, option, amc, category, nav}; cand: an mf_scheme row as a dict.

    Not capped at 1: bonuses must still separate two schemes with the same name (e.g. a legacy plan).
    """
    base = query["base"]
    cbase = normalise(cand.get("name"))
    s = 1.0 if base and base == cbase else similarity(base, cbase)
    qa, ca = amc_key(query.get("amc")), amc_key(cand.get("amc"))
    if qa and ca:
        if qa == ca or qa.split()[0] == ca.split()[0]:
            s += 0.02
        else:
            s -= 0.25
    sub = normalise(query.get("category"))
    if sub and sub in normalise(cand.get("category")):
        s += 0.02
    nav, latest = _dec(query.get("nav")), _dec(cand.get("latestNav"))
    if nav and latest and nav > 0 and latest > 0:
        off = abs(nav / latest - 1)
        if off <= Decimal("0.03"):
            s += 0.1
        elif off <= Decimal("0.10"):
            s += 0.04
        elif off > Decimal("0.5"):
            s -= 0.15
    if query.get("plan") and cand.get("plan") and query["plan"] != cand["plan"]:
        s -= 0.1  # only offered from the loose (any plan) search; never auto-matched
    if not option_compatible(query.get("option"), cand.get("optionType")):
        s -= 0.1
    return round(max(0.0, s), 4)


def rank(query: dict, candidates: list[dict]) -> list[tuple[float, dict]]:
    """Best first; equal scores prefer the scheme with the newest NAV (a live plan over a wound-up one)."""
    ranked = [(score(query, c), c) for c in candidates]
    ranked.sort(key=lambda t: (-t[0], -_ordinal(t[1].get("latestNavDate")), t[1]["schemeCode"]))
    return ranked


def _ordinal(d) -> int:
    if not d:
        return 0
    if isinstance(d, date):
        return d.toordinal()
    try:
        return date.fromisoformat(str(d)[:10]).toordinal()
    except ValueError:
        return 0


def query_for(row: dict) -> dict:
    name = row.get("name") or ""
    qty, value = _dec(row.get("qty")), _dec(row.get("value"))
    nav = _dec(row.get("price"))
    if nav is None and qty and value and qty > 0:
        nav = value / qty
    return {
        "base": normalise(name),
        "plan": parse_plan(name),
        "option": parse_option(name),
        "amc": row.get("amc"),
        "category": row.get("category"),
        "nav": nav,
    }


def match(row: dict, candidates: list[dict], loose: list[dict] | None = None) -> dict:
    """Decide for one row -> {schemeCode, schemeName, matchScore, candidates}.

    candidates: same plan / compatible option. loose: any plan / option, consulted only when there is no
    confident match, to offer (never auto-pick) e.g. a fund the master lists under the other plan.
    schemeCode is set only for a confident match; candidates (top 3, score >= CANDIDATE_MIN) are always
    returned so the preview can offer them.
    """
    q = query_for(row)
    ranked = [(s, c) for s, c in rank(q, candidates) if s >= CANDIDATE_MIN]
    strict = {c["schemeCode"] for _, c in ranked}
    if loose and not _confident(ranked):
        extra = [(s, c) for s, c in rank(q, loose) if s >= CANDIDATE_MIN and c["schemeCode"] not in strict]
        ranked = sorted(ranked + extra, key=lambda t: -t[0])
    top = [_cand_out(s, c) for s, c in ranked[:TOP_N]]
    out = {"schemeCode": None, "schemeName": None, "matchScore": None, "candidates": top}
    if not ranked:
        return out
    if _confident(ranked) and ranked[0][1]["schemeCode"] in strict:
        best_s, best = ranked[0]
        out.update(schemeCode=best["schemeCode"], schemeName=best["name"], matchScore=min(1.0, best_s))
    return out


def _confident(ranked: list[tuple[float, dict]]) -> bool:
    if not ranked:
        return False
    best_s, best = ranked[0]
    rival = next((s for s, c in ranked[1:] if c["schemeCode"] != best["schemeCode"]), None)
    return best_s >= MATCH_MIN and (rival is None or best_s - rival >= MATCH_MARGIN)


def _cand_out(s: float, c: dict) -> dict:
    return {
        "schemeCode": c["schemeCode"],
        "name": c["name"],
        "amc": c.get("amc"),
        "category": c.get("category"),
        "plan": c.get("plan"),
        "optionType": c.get("optionType"),
        "nav": None if c.get("latestNav") is None else str(c["latestNav"]),
        "score": min(1.0, s),
    }


def option_compatible(want: str | None, have: str | None) -> bool:
    if want is None or have is None:
        return True
    if want == have:
        return True
    return want == "idcw" and have == "idcw_reinvest"
