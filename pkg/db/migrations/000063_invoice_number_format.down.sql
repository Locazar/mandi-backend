-- Restore six-digit zero-padded invoice numbers (e.g. LZ/2026-27/03 → LZ/2026-27/000003).
-- PDFs are cleared so they re-render with the old number on rollback.
UPDATE subscription_invoices
SET
    invoice_number   = regexp_replace(
                           invoice_number,
                           '/(\d+)$',
                           '/' || lpad(regexp_replace(invoice_number, '^.*/(\d+)$', '\1'), 6, '0')
                       ),
    pdf_object_key   = NULL,
    pdf_generated_at = NULL
WHERE invoice_number ~ '/\d+$'
  AND length(regexp_replace(invoice_number, '^.*/(\d+)$', '\1')) < 6;
