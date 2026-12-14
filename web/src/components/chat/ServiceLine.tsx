export function ServiceLine({ text }: { text: string }) {
  return (
    <div className="flex justify-center">
      <p className="max-w-full break-words rounded-full border border-line bg-surface-2 px-3 py-1 text-center text-[12px] text-muted">
        {text}
      </p>
    </div>
  );
}
