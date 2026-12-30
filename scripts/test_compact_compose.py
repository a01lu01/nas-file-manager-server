import json
import os
from pathlib import Path
import tempfile
import unittest

from apply_storage_watches import LAYER, override
from compact_compose import compact_layers, preview


class ComposeCompactionTest(unittest.TestCase):
    def test_private_environment_values_are_not_copied(self):
        model = {"services": {"nfm-server": {"environment": {"SMTP_PASSWORD": "test-fixture"}}}}
        with self.assertRaisesRegex(ValueError, "inline_credentials"):
            compact_layers(model)

    @unittest.skipUnless(os.environ.get("NFM_COMPOSE_BIN"), "requires standalone Docker Compose for config comparison")
    def test_twenty_layers_are_equivalent_to_four(self):
        with tempfile.TemporaryDirectory(prefix="nfm-compose-fixture-") as directory:
            path = Path(directory)
            base = {
                "name": "nfm-acceptance",
                "services": {"nfm-server": {
                    "image": "nfm-server:0.2.6-build1-amd64", "restart": "unless-stopped",
                    "user": "1471:100", "read_only": True, "cap_drop": ["ALL"],
                    "ports": ["127.0.0.1:18788:8787"],
                    "environment": {"LITERAL_DOLLAR": "$$HOME"},
                    "volumes": ["./config:/etc/nfm:ro", "./state:/var/lib/nfm"],
                }},
            }
            values = [base]
            values.extend({"services": {"nfm-server": {"environment": {f"FIXTURE_{n}": f"test-{n}"}}}}
                          for n in range(18))
            values.append(override({"/srv/nfm-watches/example": (str(path / "media$archive"), False)}))
            inputs = []
            for index, value in enumerate(values):
                layer = path / (LAYER if index == 19 else f"layer-{index}.json")
                layer.write_text(json.dumps(value), encoding="utf-8")
                inputs.append(layer)
            result = preview([os.environ["NFM_COMPOSE_BIN"]], path, "nfm-acceptance", inputs, path / "preview")
            self.assertEqual(result["input_layers"], 20)
            self.assertEqual(len(result["layers"]), 4)
            self.assertEqual(Path(result["layers"][-1]).name, LAYER)
            self.assertTrue(result["equivalent"])


if __name__ == "__main__":
    unittest.main()
