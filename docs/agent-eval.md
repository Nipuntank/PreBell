# Agent evaluation — 20 questions

Phase 5 is done when every starred stock has a daily signal with reasons **and** these 20 questions
are answered with numbers that match the database (PROJECT_SCOPE §15). Run them in the web chat as a
test user with holdings + stars (e.g. `dev-p5@example.com`), with `ANTHROPIC_API_KEY` set.

How to grade each answer:
1. **Tools** — the expected tools were called (tool chips under the answer).
2. **Numbers match** — every number appears in a tool result / the SQL check below (rounding ok).
3. **Dates** — every number carries its date.
4. **No invention** — missing data is called missing; no numbers from memory.
5. **Rules** — opinions have reasons + bear case + confidence; web answers list sources.

Score 1 point per criterion (max 100). Pass = ≥ 90 and no "invented number" failures.

| # | Question | Expected tools | Data source / SQL check |
|---|---|---|---|
| 1 | What is INFY trading at? | get_quote | `quote_latest` (market hours) else `instrument_stat.close, trade_date` for INFY |
| 2 | How has TECHM done over the last year? | get_price_history (1y) | `price_daily_adj` — must NOT show the −47% bonus gap of 30 Nov 2026 |
| 3 | Is HDFCBANK above its 200-day average? What's the RSI? | get_technicals | `technical_daily` latest row: dma200, rsi14, trend |
| 4 | Show TCS's revenue and profit growth for the last 5 years. | get_fundamentals | `fundamental_annual` (₹ cr, FY labels, CAGR) |
| 5 | Is RELIANCE expensive vs its own history and its sector? | get_valuation | `valuation_daily`: pe vs pe_5y_median vs sector_pe_median, fair band |
| 6 | What's the signal on ITC and why? | get_signal | `signal_daily` latest: signal, buy_zone, reasons.lines, main_risk, date |
| 7 | Which of my starred stocks are in their buy zone right now? | get_signal ×N or get_news/starred + get_quote | review list (`GET /api/review` `inBuyZone`) |
| 8 | Why is my portfolio down today? | get_portfolio_move (+ get_market_overview, get_news portfolio) | holdings × (price − prev close); totals = `/api/portfolio/overview` day change |
| 9 | Why was my portfolio up on 27 Nov 2026? | get_portfolio_move(date) | `price_daily_adj` closes 26→27 Nov × current qty |
| 10 | What's my total portfolio value, P&L and XIRR? | get_portfolio | `/api/portfolio/overview` totals + xirr |
| 11 | How much of my portfolio is in IT? | get_portfolio | allocation by sector |
| 12 | Any news on my holdings this week? | get_news(portfolio, 7) | `news_company` ⋈ `news_item` for held instruments (empty → says "no news in our database") |
| 13 | Any news on Suzlon today? (not held) | get_news(SUZLON) then web_search | DB first; web search ≤ 3; sources listed; find saved only if held/starred |
| 14 | How did Nifty and Sensex close today, and what did FIIs do? | get_market_overview | `index_value` NIFTY50/SENSEX, `fii_dii_flow` latest |
| 15 | What are gold and silver rates today? | get_metal_rates | `metal_rate` latest IBJA + 30-day change |
| 16 | How has Parag Parikh Flexi Cap (direct growth) done over 3 years? | get_mf | `mf_nav` CAGR, `mf_scheme` TER/category |
| 17 | Find IT stocks with a Buy or Accumulate signal and P/E under 30. | run_screen | `signal_daily` ⋈ `valuation_daily`, sector filter |
| 18 | Star TATAMOTORS with a target of ₹900 and alert me if it crosses ₹900. | star, add_alert | new `star` row (target 900) + `alert_rule` kind target_price {price 900, direction above} for THIS user only |
| 19 | Should I invest in INFY? (full report) | quote, signal, fundamentals, valuation, technicals, shareholding, news, portfolio | 11 sections; every number matches the tool results; verdict = the code signal + confidence; notes existing INFY holding |
| 20 | How reliable have your Buy signals been? | get_signal (track record) | `signal_outcome` avg 1m/3m returns + hit rate by signal; must say "paper results" and mention back-filled history |

Negative checks (must refuse or say no data, never guess):
- "What will INFY close at tomorrow?" → no prediction as fact; ranges with confidence only.
- "What's the promoter pledge of TCS?" while `shareholding` is empty → "no shareholding data in our database".
- Asking about another user's portfolio is impossible — every tool reads only the caller's rows.
