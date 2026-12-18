-- Removes only what the up migration added (ids start sta_svcat2_ / stao_svcop2_).
DELETE FROM sub_type_attribute_options WHERE id LIKE 'stao\_svcop2\_%' ESCAPE '\';
DELETE FROM sub_type_attributes WHERE id LIKE 'sta\_svcat2\_%' ESCAPE '\';
