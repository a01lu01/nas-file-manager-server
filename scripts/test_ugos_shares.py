import unittest
from ugos_shares import index


class ShareExport(unittest.TestCase):
    def test_eligible(self):
        sample = """[global]
password = secret
[Users]
path = /volume1/Users/
[业务]
path = /volume2/业务
valid users = owner
[disabled]
available = No
path = /volume1/disabled
[dup]
path = /volume1/dup
[Dup]
path = /volume2/Dup
[alias]
path = /volume1/other
[child]
path = /volume1/root/child
[homes]
path = /volume1/homes
"""
        self.assertEqual(index(sample), "[Users]\npath = /volume1/Users\n[业务]\npath = /volume2/业务\n")
