export type Allowance = {
  metric: string;
  free: number;
  accounts: number;
  candidates: number;
  established: number;
  transient: number;
  unmapped: number;
  higher: number;
  previous: number | null;
  topFive: number;
  volume: number;
};

export const defaults = {
  price: "39",
  premium: "99",
  conversion: "25",
  increment: "5",
  discount: "20",
};

// Money is stored in cents. Round the annual invoice once, then allocate
// the invoice over twelve months before rounding the aggregate projection.
export function quote(terms: typeof defaults, annual: boolean, tiered: boolean) {
  const fields = [terms.price, terms.conversion, terms.increment];
  if (annual) fields.push(terms.discount);
  if (tiered) fields.push(terms.premium);
  if (
    !fields.every((v) => /^[0-9]{1,6}([.][0-9]{1,2})?$/.test(v)) ||
    Number(terms.conversion) > 100 ||
    (annual && Number(terms.discount) > 100) ||
    (tiered && Number(terms.premium) < Number(terms.price))
  )
    return null;
  const months = annual ? 12 : 1;
  const discount = annual ? Math.round(Number(terms.discount) * 100) : 0;
  const invoice = (v: string) =>
    Math.round((Math.round(Number(v) * 100) * months * (10000 - discount)) / 10000);
  const base = invoice(terms.price);
  const high = tiered ? invoice(terms.premium) : base;
  const extra = Math.round(Number(terms.increment) * 100) * months;
  const conversion = Math.round(Number(terms.conversion) * 100);
  function project(count: number, upper: number, total: number | null) {
    const premium = tiered ? upper : 0;
    const gross = (count - premium) * base + premium * high;
    const margin = gross - count * extra;
    const revenue = Math.round((gross * conversion) / (months * 10000));
    const net = total == null ? null : Math.round((margin * conversion) / (months * 10000)) - total;
    const needed = total == null || margin <= 0 ? null : Math.ceil((total * months * count) / margin);
    const largest = premium > 0 ? high : base;
    const withoutLargest =
      total == null || count === 0
        ? null
        : Math.round(((margin - largest + extra) * conversion) / (months * 10000)) - total;
    return { expected: (count * conversion) / 10000, revenue, net, needed, withoutLargest };
  }
  return { base, high, profitable: base > extra, project };
}
