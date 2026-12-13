import { Link } from "react-router-dom";
import {
  Avatar,
  Badge,
  Box,
  Button,
  Callout,
  Card,
  Container,
  Flex,
  Heading,
  Separator,
  Text,
} from "@radix-ui/themes";
import { Award, QrCode, ShieldCheck } from "lucide-react";
import { useSite } from "../contexts/SiteContext";
import { AppearanceToggle } from "../components/AppearanceToggle";

export function LandingPage() {
  const { config } = useSite();

  return (
    <Box style={{ minHeight: "100vh", display: "flex", flexDirection: "column" }}>
      <Flex justify="end" p="4">
        <AppearanceToggle />
      </Flex>

      <Container size="1" px="4" style={{ flex: 1, display: "flex", alignItems: "center" }}>
        <Card size="4" variant="surface" style={{ width: "100%" }}>
          <Flex direction="column" align="center" gap="4" py="3" style={{ textAlign: "center" }}>
            {config.logo_url ? (
              <img
                src={config.logo_url}
                alt={config.site_name}
                style={{ height: 64, maxWidth: 200, objectFit: "contain" }}
              />
            ) : (
              <Avatar
                size="6"
                radius="large"
                variant="soft"
                fallback={<Award size={32} />}
              />
            )}

            <Flex direction="column" gap="1" align="center">
              <Heading size="7" weight="bold">
                {config.site_name}
              </Heading>
              {config.site_subtitle && (
                <Text size="3" color="gray">
                  {config.site_subtitle}
                </Text>
              )}
            </Flex>

            <Badge
              color={config.allow_scoring ? "green" : "amber"}
              variant="soft"
              size="2"
              radius="full"
            >
              {config.allow_scoring ? "评分通道开放中" : "评分通道暂未开放"}
            </Badge>

            <Callout.Root variant="soft" style={{ width: "100%", textAlign: "left" }}>
              <Callout.Icon>
                <QrCode size={18} />
              </Callout.Icon>
              <Callout.Text>
                请评委扫描专属评分二维码，或通过管理员下发的专属链接直接进入评分界面。
              </Callout.Text>
            </Callout.Root>

            <Separator size="4" />

            <Flex justify="center" width="100%">
              <Button asChild variant="soft" color="gray" size="2">
                <Link to="/manage">
                  <ShieldCheck size={16} />
                  管理员入口
                </Link>
              </Button>
            </Flex>
          </Flex>
        </Card>
      </Container>
    </Box>
  );
}
