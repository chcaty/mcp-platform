import unittest
from types import SimpleNamespace

from platform_user import REQUEST_ID_KEY, USER_CONTEXT_KEY, get_current_user, read_request_id


class PlatformUserTests(unittest.TestCase):
    def test_identity_and_request_id_from_both_sdk_metadata_shapes(self):
        entries = {
            USER_CONTEXT_KEY: {
                "subject": "alice", "issuer": "https://issuer",
                "groups": None, "roles": None, "audience": None,
                "wecom_department_ids": [0, 20], "departmentId": 0,
            },
            REQUEST_ID_KEY: "req-1",
        }
        for meta in (SimpleNamespace(model_extra=entries), entries):
            request = SimpleNamespace(meta=meta)
            for ctx in (request, SimpleNamespace(request_context=request)):
                with self.subTest(meta=type(meta).__name__, context=ctx):
                    user = get_current_user(ctx)
                    self.assertEqual(user.subject, "alice")
                    self.assertEqual((user.groups, user.roles, user.audience), ((), (), ()))
                    self.assertEqual((user.wecom_department_ids, user.department_id), ((0, 20), 0))
                    self.assertEqual(read_request_id(meta), "req-1")

    def test_arguments_cannot_substitute_for_missing_request_metadata(self):
        request = SimpleNamespace(meta=None, arguments={USER_CONTEXT_KEY: {"subject": "forged"}})
        self.assertIsNone(get_current_user(request))
        self.assertIsNone(read_request_id(SimpleNamespace(model_extra=None)))
