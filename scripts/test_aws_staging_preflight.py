import unittest
from aws_staging_preflight import mongo_target


class StagingPreflightTests(unittest.TestCase):
    def test_matching_test_endpoint_omits_credentials(self):
        result = mongo_target(["MONGO_URI=mongodb://secret-user:secret-password@172.17.0.5:27017/", "DB_NAME=test"], {"172.17.0.5"})
        self.assertTrue(result["declared_endpoint_is_test_container"])
        self.assertNotIn("secret", repr(result))

    def test_non_test_endpoint_is_never_approved(self):
        result = mongo_target(["MONGO_URI=mongodb://production.internal/"], {"172.17.0.5"})
        self.assertFalse(result["declared_endpoint_is_test_container"])

    def test_missing_environment_is_unknown(self):
        self.assertFalse(mongo_target([], {"test"})["runtime_environment_verified"])


if __name__ == "__main__":
    unittest.main()
