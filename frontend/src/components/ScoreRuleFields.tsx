import {
  Flex,
  Grid,
  Select,
  Switch,
  Text,
  TextField,
} from "@radix-ui/themes";
import type { ScoreValueType } from "../api/types";

export interface ScoreRuleFormValues {
  score_value_type: ScoreValueType;
  score_min: string;
  score_max: string;
  allow_duplicate_scores: boolean;
  exclude_extreme_scores: boolean;
  exclude_lowest_count: number;
  exclude_highest_count: number;
}

interface ScoreRuleFieldsProps {
  value: ScoreRuleFormValues;
  onChange: (next: ScoreRuleFormValues) => void;
  disabled?: boolean;
  lockScale?: boolean;
}

export function ScoreRuleFields({ value, onChange, disabled, lockScale }: ScoreRuleFieldsProps) {
  const step = value.score_value_type === "integer" ? "1" : "0.01";
  const scaleDisabled = Boolean(disabled || lockScale);

  return (
    <Flex direction="column" gap="3">
      <Grid columns={{ initial: "1", sm: "3" }} gap="3">
        <Flex direction="column" gap="1">
          <Text as="label" size="2" weight="medium">
            合法数值类型
          </Text>
          <Select.Root
            value={value.score_value_type}
            onValueChange={(v) =>
              onChange({ ...value, score_value_type: v as ScoreValueType })
            }
            disabled={scaleDisabled}
          >
            <Select.Trigger />
            <Select.Content>
              <Select.Item value="integer">仅整数</Select.Item>
              <Select.Item value="decimal">仅小数（最多两位）</Select.Item>
              <Select.Item value="integer_decimal">整数或小数</Select.Item>
            </Select.Content>
          </Select.Root>
        </Flex>

        <Flex direction="column" gap="1">
          <Text as="label" size="2" weight="medium">
            最低分
          </Text>
          <TextField.Root
            type="number"
            step={step}
            value={value.score_min}
            disabled={scaleDisabled}
            onChange={(e) => onChange({ ...value, score_min: e.target.value })}
          />
        </Flex>

        <Flex direction="column" gap="1">
          <Text as="label" size="2" weight="medium">
            最高分
          </Text>
          <TextField.Root
            type="number"
            step={step}
            value={value.score_max}
            disabled={scaleDisabled}
            onChange={(e) => onChange({ ...value, score_max: e.target.value })}
          />
        </Flex>
      </Grid>

      <Flex gap="5" wrap="wrap" align="center">
        <Text as="label" size="2">
          <Flex align="center" gap="2">
            <Switch
              checked={value.allow_duplicate_scores}
              disabled={scaleDisabled}
              onCheckedChange={(checked) =>
                onChange({ ...value, allow_duplicate_scores: checked })
              }
            />
            允许不同选手打相同分数
          </Flex>
        </Text>

        <Text as="label" size="2">
          <Flex align="center" gap="2">
            <Switch
              checked={value.exclude_extreme_scores}
              disabled={disabled}
              onCheckedChange={(checked) =>
                onChange({ ...value, exclude_extreme_scores: checked })
              }
            />
            统计时去掉极值分
          </Flex>
        </Text>
      </Flex>

      {value.exclude_extreme_scores && (
        <Grid columns="2" gap="3">
          <Flex direction="column" gap="1">
            <Text as="label" size="2" weight="medium">
              去掉最低分数量
            </Text>
            <TextField.Root
              type="number"
              min={0}
              step={1}
              value={String(value.exclude_lowest_count)}
              disabled={disabled}
              onChange={(e) =>
                onChange({
                  ...value,
                  exclude_lowest_count: Math.max(0, parseInt(e.target.value || "0", 10) || 0),
                })
              }
            />
          </Flex>
          <Flex direction="column" gap="1">
            <Text as="label" size="2" weight="medium">
              去掉最高分数量
            </Text>
            <TextField.Root
              type="number"
              min={0}
              step={1}
              value={String(value.exclude_highest_count)}
              disabled={disabled}
              onChange={(e) =>
                onChange({
                  ...value,
                  exclude_highest_count: Math.max(0, parseInt(e.target.value || "0", 10) || 0),
                })
              }
            />
          </Flex>
        </Grid>
      )}
    </Flex>
  );
}
