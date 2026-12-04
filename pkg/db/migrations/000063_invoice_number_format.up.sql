-- Strip leading zeros from existing invoice numbers so they match the new
-- two-digit-minimum format (e.g. LZ/2026-27/000003 → LZ/2026-27/03).
-- pdf_object_key and pdf_generated_at are cleared so the PDF is re-rendered
-- on the next download, printing the corrected invoice number inside it.
-- Only rows whose number ends in /0+digits are touched; already-short numbers
-- and any that don't match the pattern are left untouched.
UPDATE subscription_invoices
SET
    invoice_number    = regexp_replace(invoice_number, '/0+(\d+)$', '/\1'),
    pdf_object_key    = NULL,
    pdf_generated_at  = NULL
WHERE invoice_number ~ '/0{1,}\d+$';
