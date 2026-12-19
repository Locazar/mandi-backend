-- Removes only what the up migration added (ids start sta_svcat3_ / stao_svcop3_).
DELETE FROM sub_type_attribute_options WHERE id LIKE 'stao\_svcop3\_%' ESCAPE '\';
DELETE FROM sub_type_attributes WHERE id LIKE 'sta\_svcat3\_%' ESCAPE '\';
