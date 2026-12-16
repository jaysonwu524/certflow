import { defineConfig, globalIgnores } from "eslint/config";
import nextCoreWebVitals from "eslint-config-next/core-web-vitals";
import nextTypeScript from "eslint-config-next/typescript";

export default defineConfig([
  ...nextCoreWebVitals,
  ...nextTypeScript,
  {
    files: ["**/*.tsx"],
    rules: {
      "no-restricted-syntax": [
        "error",
        {
          selector: "JSXOpeningElement[name.type='JSXIdentifier'][name.name=/^(a|button|input|textarea|select|option|label|fieldset|form|details|summary|dialog|table|thead|tbody|tr|th|td|progress|meter|kbd)$/]",
          message: "Use the corresponding HeroUI component or a shared component from components/ui.",
        },
      ],
    },
  },
  globalIgnores([".next/**", "node_modules/**"]),
]);
