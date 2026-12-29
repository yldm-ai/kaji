export function Points({ items }: { items: readonly string[] }) {
  return (
    <ul className="mt-6 border-b border-line">
      {items.map((item) => (
        <li key={item} className="border-t border-line py-3 leading-relaxed">
          {item}
        </li>
      ))}
    </ul>
  );
}
