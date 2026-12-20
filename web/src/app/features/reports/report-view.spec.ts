import { parseReport, readVerdict, scoreTone } from './report-view';

const MD = `# ACME — should I invest?

### 1. Snapshot
* **Price:** ₹1,184.40 (close, 30 Nov 2026)
* **Market Cap:** ₹4,79,314.84 crore
* **Signal:** Hold (Score: 57.99 / 100, 30 Nov 2026)

### 2. Business
Acme makes **widgets** <script>x</script> for everyone.

### 3. Financials
* **Revenue (FY26):** ₹1,000 crore
* plain bullet without a label

### 9. Bull Case / Bear Case
* **Bull Case:** cheap and growing.
* **Bear Case:** slow demand.

### 11. Verdict
* **Signal:** Hold (Score: 57.99 / 100)
* **Factor Scores:** Fundamentals: 58.31 | Valuation: 71.61 | Momentum: 32.27
* **View:** Patient stance.
* **Confidence:** Medium

Not investment advice — rule-based signals.`;

describe('report view parser', () => {
  const r = parseReport(MD);

  it('takes the title out and splits numbered sections with kinds and icons', () => {
    expect(r.title).toBe('ACME — should I invest?');
    expect(r.sections.map((s) => [s.num, s.title, s.kind])).toEqual([
      [1, 'Snapshot', 'snapshot'], [2, 'Business', 'generic'], [3, 'Financials', 'generic'],
      [9, 'Bull Case / Bear Case', 'bullbear'], [11, 'Verdict', 'verdict'],
    ]);
    expect(r.sections[2].icon).toBe('pi pi-wallet');
    expect(r.footnote).toBe('Not investment advice — rule-based signals.');
    expect(r.sections[4].blocks.some((b) => b.kind === 'md')).toBeFalse(); // footnote not left in the verdict
  });

  it('turns **Label:** bullets into rows, splitting the snapshot note', () => {
    const snap = r.sections[0].kvs;
    expect(snap.map((k) => [k.label, k.value, k.note])).toEqual([
      ['Price', '₹1,184.40', 'close, 30 Nov 2026'], ['Market Cap', '₹4,79,314.84 crore', null], ['Signal', 'Hold', 'Score: 57.99 / 100, 30 Nov 2026'],
    ]);
    const fin = r.sections[2].blocks;
    expect(fin[0].kind).toBe('kv');
    expect(fin[1].kind).toBe('md'); // the unlabelled bullet stays Markdown
  });

  it('escapes HTML in section text', () => {
    const html = (r.sections[1].blocks[0] as { html: string }).html;
    expect(html).toContain('<strong>widgets</strong>');
    expect(html).not.toContain('<script>');
  });

  it('reads the verdict: signal, score, factors, confidence, view', () => {
    const v = readVerdict(r.sections[4], null)!;
    expect(v.signal).toBe('hold');
    expect(v.score).toBe(57.99);
    expect(v.factors).toEqual([{ label: 'Fundamentals', value: 58.31 }, { label: 'Valuation', value: 71.61 }, { label: 'Momentum', value: 32.27 }]);
    expect(v.confidence).toBe('Medium');
    expect(v.view).toBe('Patient stance.');
    expect(readVerdict(r.sections[4], 'buy')!.signal).toBe('buy'); // stored signal wins
  });

  it('colours scores and falls back for reports without sections', () => {
    expect([scoreTone(72), scoreTone(50), scoreTone(10)]).toEqual(['gain', 'warn', 'loss']);
    expect(parseReport('just a paragraph').sections).toEqual([]);
  });
});
